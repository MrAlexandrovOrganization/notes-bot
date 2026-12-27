package webapp

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"notes-bot/internal/diaryreview"
	"notes-bot/internal/galleryreview"
)

func (a *App) galleryAlbums(w http.ResponseWriter, r *http.Request) error {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return galleryreview.ErrInvalid
	}
	id := r.PathValue("album")
	for name, values := range q {
		if len(values) != 1 {
			return galleryreview.ErrInvalid
		}
		switch name {
		case "offset":
		case "order":
			if id == "" || values[0] != "timeline" {
				return galleryreview.ErrInvalid
			}
		case "section", "revision", "timeline_revision":
			if !q.Has("order") || values[0] == "" {
				return galleryreview.ErrInvalid
			}
		case "pending":
			if id == "" || q.Has("order") || values[0] != "true" && values[0] != "false" {
				return galleryreview.ErrInvalid
			}
		default:
			return galleryreview.ErrInvalid
		}
	}
	offset := 0
	if q.Has("offset") {
		offset, err = strconv.Atoi(q.Get("offset"))
		if err != nil {
			return galleryreview.ErrInvalid
		}
	}
	if id != "" {
		query := galleryreview.AlbumQuery{
			Offset: offset, Pending: q.Get("pending") == "true", Order: q.Get("order"), Section: q.Get("section"),
			Revision: q.Get("revision"), TimelineRevision: q.Get("timeline_revision"),
		}
		page, err := a.Gallery.ReadAlbum(r.Context(), id, query)
		if err != nil {
			return err
		}
		// Gallery may have just restarted. Only refill a known missing
		// directory on the first page. A failed refresh must not hide photos.
		if offset == 0 && page.DirectoryAvailable != nil && !*page.DirectoryAvailable {
			refresh, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			defer cancel()
			if a.publishGalleryDirectory(refresh, diaryreview.People{}, false) {
				if fresh, err := a.Gallery.ReadAlbum(refresh, id, query); err == nil {
					page = fresh
				} else if query.Order == "timeline" && err == galleryreview.ErrConflict {
					return err
				}
			}
		}
		galleryAlbumJSON(w, r, page)
		return nil
	}
	list, err := a.Gallery.Albums(r.Context(), offset)
	if err != nil {
		return err
	}
	galleryAlbumJSON(w, r, list)
	return nil
}

// Only compress large, validated album pages. JPEG previews and requests
// carrying arbitrary user input do not pass through this writer.
func galleryAlbumJSON(w http.ResponseWriter, r *http.Request, page any) {
	w.Header().Add("Vary", "Accept-Encoding")
	if !acceptsGalleryGzip(r.Header) {
		mobileJSON(w, http.StatusOK, page)
		return
	}
	data, err := json.Marshal(page)
	if err != nil {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	data = append(data, '\n')
	if len(data) < 4096 {
		_, _ = w.Write(data)
		return
	}
	w.Header().Set("Content-Encoding", "gzip")
	z, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
	_, _ = z.Write(data)
	_ = z.Close()
}

func acceptsGalleryGzip(header http.Header) bool {
	for _, line := range header.Values("Accept-Encoding") {
		for token := range strings.SplitSeq(line, ",") {
			coding, params, hasParams := strings.Cut(token, ";")
			if !strings.EqualFold(strings.TrimSpace(coding), "gzip") {
				continue
			}
			if !hasParams {
				return true
			}
			name, value, ok := strings.Cut(params, "=")
			q, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
			return ok && strings.EqualFold(strings.TrimSpace(name), "q") && err == nil && q > 0 && q <= 1
		}
	}
	return false
}

func (a *App) galleryMarks(w http.ResponseWriter, r *http.Request) error {
	var req galleryreview.FaceMarks
	if r.URL.RawQuery != "" {
		return galleryreview.ErrInvalid
	}
	r.Body = http.MaxBytesReader(w, r.Body, galleryreview.MaxFaceMarksBytes)
	if !mobileDecode(w, r, &req) {
		return nil
	}
	result, err := a.Gallery.MarkFaces(r.Context(), req)
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, result)
	return nil
}

func (a *App) galleryMove(w http.ResponseWriter, r *http.Request) error {
	var req galleryreview.FaceMove
	if r.URL.RawQuery != "" {
		return galleryreview.ErrInvalid
	}
	if !mobileDecode(w, r, &req) {
		return nil
	}
	result, err := a.Gallery.MoveFaces(r.Context(), req)
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, result)
	return nil
}

func (a *App) galleryAlbumPreview(w http.ResponseWriter, r *http.Request) error {
	var req galleryreview.AlbumAssignment
	if r.URL.RawQuery != "" {
		return galleryreview.ErrInvalid
	}
	if !mobileDecode(w, r, &req) {
		return nil
	}
	result, err := a.Gallery.PreviewAlbums(r.Context(), req)
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, result)
	return nil
}

func (a *App) galleryAssign(w http.ResponseWriter, r *http.Request) error {
	var req galleryreview.AlbumAssignment
	if r.URL.RawQuery != "" {
		return galleryreview.ErrInvalid
	}
	if !mobileDecode(w, r, &req) {
		return nil
	}
	var result galleryreview.AlbumResult
	var err error
	if req.CreatePersonName != "" {
		result, err = a.createGalleryPerson(r.Context(), req)
	} else {
		result, err = a.Gallery.AssignAlbums(r.Context(), req)
	}
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, result)
	return nil
}

// Remove the opt-in before checking each route's original query contract.
func albumSuggestionQuery(raw string) (url.Values, bool, error) {
	q, err := url.ParseQuery(raw)
	if err != nil || q.Has("singletons") && (len(q["singletons"]) != 1 || q.Get("singletons") != "1") {
		return nil, false, galleryreview.ErrInvalid
	}
	singletons := q.Has("singletons")
	q.Del("singletons")
	return q, singletons, nil
}

func (a *App) galleryAlbumSuggestions(w http.ResponseWriter, r *http.Request) error {
	q, singletons, err := albumSuggestionQuery(r.URL.RawQuery)
	if err != nil || len(q) != 1 || len(q["revision"]) != 1 {
		return galleryreview.ErrInvalid
	}
	result, err := a.Gallery.Suggestions(r.Context(), galleryreview.AlbumRef{
		ID: r.PathValue("album"), Revision: q.Get("revision"),
	}, singletons)
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, result)
	return nil
}

func (a *App) galleryQuickAssign(w http.ResponseWriter, r *http.Request) error {
	if r.URL.RawQuery != "" {
		return galleryreview.ErrInvalid
	}
	// A present destination is a revision guard. Do not silently drop it
	// when a malformed client sends null instead of an album reference.
	var req struct {
		galleryreview.AlbumAssignment
		Destination json.RawMessage `json:"destination"`
	}
	if !mobileDecode(w, r, &req) {
		return nil
	}
	if req.Destination != nil {
		var ref galleryreview.AlbumRef
		if decodeMobileJSON(bytes.NewReader(req.Destination), &ref) != nil {
			return galleryreview.ErrInvalid
		}
		req.AlbumAssignment.Destination = &ref
	}
	result, err := a.Gallery.QuickAssignAlbum(r.Context(), req.AlbumAssignment)
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, result)
	return nil
}

func (a *App) galleryAlbumQueue(w http.ResponseWriter, r *http.Request) error {
	q, singletons, err := albumSuggestionQuery(r.URL.RawQuery)
	person := q.Get("person_id")
	if values, ok := q["person_id"]; ok {
		if len(values) != 1 || person == "" {
			return galleryreview.ErrInvalid
		}
		q.Del("person_id")
	}
	if err != nil || len(q["section"]) != 1 || len(q) > 1 && (len(q) != 2 || len(q["cursor"]) != 1 || q.Get("cursor") == "") {
		return galleryreview.ErrInvalid
	}
	page, err := a.Gallery.ReadAlbumQueue(r.Context(), q.Get("section"), q.Get("cursor"), person, singletons)
	if err != nil {
		return err
	}
	galleryAlbumJSON(w, r, page)
	return nil
}

func (a *App) gallerySuggestionDecision(w http.ResponseWriter, r *http.Request) error {
	if r.URL.RawQuery != "" {
		return galleryreview.ErrInvalid
	}
	var req galleryreview.SuggestionDecision
	if !mobileDecode(w, r, &req) {
		return nil
	}
	result, err := a.Gallery.DecideSuggestion(r.Context(), req)
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, result)
	return nil
}

func (a *App) galleryAlbumDecision(w http.ResponseWriter, r *http.Request) error {
	if r.URL.RawQuery != "" {
		return galleryreview.ErrInvalid
	}
	var req galleryreview.AlbumDecision
	if !mobileDecode(w, r, &req) {
		return nil
	}
	result, err := a.Gallery.DecideAlbum(r.Context(), req)
	if err != nil {
		return err
	}
	mobileJSON(w, http.StatusOK, result)
	return nil
}
