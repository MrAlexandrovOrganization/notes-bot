package webapp

import (
	"bufio"
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"notes-bot/internal/stash"
)

const stashPath = "/mobile/v1/stash/"

// IsStashRequest keeps private media identifiers out of HTTP traces and logs.
func IsStashRequest(r *http.Request) bool { return strings.HasPrefix(r.URL.Path, stashPath) }

func (a *App) registerStash(mux *http.ServeMux) {
	mux.HandleFunc("POST "+stashPath+"timeline", a.stashTimeline)
	mux.HandleFunc("POST "+stashPath+"search", a.stashSearch)
	mux.HandleFunc("POST "+stashPath+"image", a.stashSearch)
	mux.HandleFunc("GET "+stashPath+"{id}/preview", a.stashMedia)
	mux.HandleFunc("GET "+stashPath+"{id}/file", a.stashMedia)
}

func (a *App) stashTimeline(w http.ResponseWriter, r *http.Request) {
	if a.Stash == nil {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	var req stash.TimelineRequest
	if !mobileDecode(w, r, &req) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	page, err := a.Stash.Timeline(ctx, req)
	switch {
	case err == nil:
		mobileJSON(w, http.StatusOK, page)
	case errors.Is(err, stash.ErrInvalid):
		mobileError(w, http.StatusBadRequest)
	case errors.Is(err, stash.ErrPending):
		// In the timeline contract a Stash conflict means the anchor was deleted.
		mobileError(w, http.StatusConflict)
	default:
		mobileError(w, http.StatusServiceUnavailable)
	}
}

func (a *App) stashSearch(w http.ResponseWriter, r *http.Request) {
	if a.Stash == nil {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	var page stash.Page
	var err error
	if r.URL.Path == stashPath+"image" {
		if r.ContentLength > stash.ImageLimit {
			mobileError(w, http.StatusRequestEntityTooLarge)
			return
		}
		image := bufio.NewReader(http.MaxBytesReader(w, r.Body, stash.ImageLimit))
		header, _ := image.Peek(3)
		if r.Header.Get("Content-Type") != "image/jpeg" || http.DetectContentType(header) != "image/jpeg" {
			mobileError(w, http.StatusUnsupportedMediaType)
			return
		}
		page, err = a.Stash.Image(ctx, image)
	} else {
		var s stash.Search
		if !mobileDecode(w, r, &s) {
			return
		}
		page, err = a.Stash.Search(ctx, s)
	}
	switch {
	case err == nil:
		mobileJSON(w, http.StatusOK, page)
	case errors.Is(err, stash.ErrInvalid):
		mobileError(w, http.StatusBadRequest)
	case errors.Is(err, stash.ErrPending):
		mobileError(w, http.StatusConflict)
	default:
		mobileError(w, http.StatusServiceUnavailable)
	}
}

var stashContentRange = regexp.MustCompile(`^bytes ([0-9]+-[0-9]+|\*)/[0-9]+$`)

func (a *App) stashMedia(w http.ResponseWriter, r *http.Request) {
	if a.Stash == nil {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	preview := strings.HasSuffix(r.URL.Path, "/preview")
	res, err := a.Stash.Open(r.Context(), r.PathValue("id"), preview, r.Method == http.MethodHead, r.Header.Get("Range"))
	if errors.Is(err, stash.ErrInvalid) {
		mobileError(w, http.StatusBadRequest)
		return
	}
	if err != nil {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusNotFound, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
		mobileError(w, res.StatusCode)
		return
	case http.StatusRequestedRangeNotSatisfiable, http.StatusPartialContent:
		value := res.Header.Get("Content-Range")
		if preview || !stashContentRange.MatchString(value) {
			mobileError(w, http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Range", value)
		if res.StatusCode == http.StatusRequestedRangeNotSatisfiable {
			mobileError(w, res.StatusCode)
			return
		}
	case http.StatusOK:
		// During a rolling upgrade an older Stash may ignore Range. Never
		// turn a video probe into an unbounded download on the phone.
		if r.Header.Get("Range") != "" {
			mobileError(w, http.StatusServiceUnavailable)
			return
		}
	default:
		mobileError(w, http.StatusServiceUnavailable)
		return
	}

	contentType, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	limit := int64(512 << 20)
	if preview {
		limit = 512 << 10
	}
	if res.ContentLength > limit || preview && contentType != "image/jpeg" {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	switch contentType {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "image/heic", "image/heif", "image/avif", "video/mp4", "video/quicktime", "video/webm", "video/x-m4v":
	default:
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if res.ContentLength >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(res.ContentLength, 10))
	}
	if !preview && res.Header.Get("Accept-Ranges") == "bytes" {
		w.Header().Set("Accept-Ranges", "bytes")
	}
	w.WriteHeader(res.StatusCode)
	if r.Method != http.MethodHead {
		n, err := io.Copy(w, io.LimitReader(res.Body, limit+1))
		if err != nil || n > limit {
			// A partial original must not look like a successful transfer.
			panic(http.ErrAbortHandler)
		}
	}
}
