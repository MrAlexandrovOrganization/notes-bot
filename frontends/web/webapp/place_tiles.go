package webapp

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// PlaceTilePath serves map images inside the authenticated Automations editor.
const PlaceTilePath = "/automations/places/tiles"

const (
	maxPlaceTileZoom = 19
	maxPlaceTileSize = 1 << 20
)

var placeTileClient = &http.Client{
	Transport: &http.Transport{
		ForceAttemptHTTP2:   true,
		MaxConnsPerHost:     24,
		MaxIdleConnsPerHost: 24,
		IdleConnTimeout:     time.Minute,
	},
	Timeout: 8 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func (a *App) registerPlaceMapRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+PlaceTilePath, func(w http.ResponseWriter, r *http.Request) {
		servePlaceTile(w, r, placeTileClient)
	})
}

func servePlaceTile(w http.ResponseWriter, r *http.Request, client *http.Client) {
	zoom, x, y, valid := tileCoordinates(r.URL.Query())
	if !valid {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}
	referrer, err := url.Parse(r.Referer())
	scheme := "http"
	if cookieSecure(r) {
		scheme = "https"
	}
	if err != nil || referrer.Scheme != scheme || referrer.Host != r.Host {
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
		return
	}

	tileURL := fmt.Sprintf("https://tile.openstreetmap.org/%d/%d/%d.png", zoom, x, y)
	req, err := http.NewRequestWithContext(r.Context(), r.Method, tileURL, nil)
	if err != nil {
		http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
		return
	}
	// Identify Notes to the tile service without forwarding a document URL,
	// session, or client identity.
	req.Header.Set("Referer", scheme+"://"+r.Host+"/")
	req.Header.Set("User-Agent", "NotesPlacePicker/1.0 (https://github.com/MrAlexandrovOrganization/notes-bot)")
	for _, name := range []string{"If-Modified-Since", "If-None-Match"} {
		if value := r.Header.Get(name); value != "" {
			req.Header.Set(name, value)
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		copyTileCacheHeaders(w.Header(), resp.Header)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" || resp.ContentLength > maxPlaceTileSize {
		http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPlaceTileSize+1))
	if err != nil || len(body) > maxPlaceTileSize ||
		(r.Method != http.MethodHead && http.DetectContentType(body) != "image/png") {
		http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
		return
	}
	copyTileCacheHeaders(w.Header(), resp.Header)
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(body)
}

func tileCoordinates(query url.Values) (zoom, x, y uint64, valid bool) {
	zoom, zoomErr := strconv.ParseUint(query.Get("z"), 10, 8)
	x, xErr := strconv.ParseUint(query.Get("x"), 10, 32)
	y, yErr := strconv.ParseUint(query.Get("y"), 10, 32)
	if zoomErr != nil || xErr != nil || yErr != nil || zoom > maxPlaceTileZoom {
		return 0, 0, 0, false
	}
	limit := uint64(1) << zoom
	return zoom, x, y, x < limit && y < limit
}

func copyTileCacheHeaders(dst, src http.Header) {
	dst.Del("Set-Cookie")
	directives := []string{"private"}
	for directive := range strings.SplitSeq(src.Get("Cache-Control"), ",") {
		directive = strings.TrimSpace(directive)
		if directive != "" && !strings.EqualFold(directive, "public") {
			directives = append(directives, directive)
		}
	}
	if len(directives) == 1 && src.Get("Expires") == "" {
		directives = append(directives, "max-age=604800")
	}
	dst.Set("Cache-Control", strings.Join(directives, ", "))
	for _, name := range []string{"Age", "ETag", "Expires", "Last-Modified"} {
		if value := src.Get(name); value != "" {
			dst.Set(name, value)
		}
	}
}
