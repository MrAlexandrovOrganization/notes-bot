package webapp

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type placeTileRoundTripper func(*http.Request) (*http.Response, error)

func (roundTrip placeTileRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	return roundTrip(r)
}

func TestPlaceTileRelay(t *testing.T) {
	const origin = "https://notes.invalid"
	const pngHeader = "\x89PNG\r\n\x1a\n"
	hits := 0
	client := &http.Client{Transport: placeTileRoundTripper(func(req *http.Request) (*http.Response, error) {
		hits++
		require.Equal(t, "https://tile.openstreetmap.org/2/1/3.png", req.URL.String())
		require.Equal(t, origin+"/", req.Referer())
		require.Contains(t, req.UserAgent(), "NotesPlacePicker")
		require.Empty(t, req.Header.Get("Authorization"))
		require.Empty(t, req.Cookies())
		response := &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(pngHeader)),
		}
		response.Header.Set("Cache-Control", "public, max-age=3600")
		response.Header.Set("Content-Type", "image/png")
		response.Header.Set("ETag", `"sample"`)
		if req.Header.Get("If-None-Match") == `"sample"` {
			response.StatusCode = http.StatusNotModified
		}
		return response, nil
	})}
	request := func(query, referer, etag string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, origin+PlaceTilePath+query, nil)
		r.Header.Set("Referer", referer)
		r.Header.Set("If-None-Match", etag)
		r.Header.Set("Authorization", "Bearer synthetic")
		r.AddCookie(&http.Cookie{Name: "notes_automations", Value: "synthetic"})
		w := httptest.NewRecorder()
		w.Header().Set("Set-Cookie", "session=synthetic")
		servePlaceTile(w, r, client)
		return w
	}

	const valid = "?z=2&x=1&y=3"
	require.Equal(t, http.StatusBadRequest, request("?z=2&x=4&y=3", origin, "").Code)
	require.Equal(t, http.StatusBadRequest, request("?z=20&x=1&y=3", origin, "").Code)
	require.Equal(t, http.StatusForbidden, request(valid, "https://other.invalid/", "").Code)
	require.Zero(t, hits)
	response := request(valid, origin+"/automations/places/abc?private=1", "")
	require.Equal(t, http.StatusOK, response.Code)
	require.Equal(t, pngHeader, response.Body.String())
	require.Equal(t, "image/png", response.Header().Get("Content-Type"))
	require.Equal(t, "private, max-age=3600", response.Header().Get("Cache-Control"))
	require.Empty(t, response.Result().Cookies())
	unchanged := request(valid, origin, `"sample"`)
	require.Equal(t, http.StatusNotModified, unchanged.Code)
	require.Empty(t, unchanged.Body.String())
	require.Equal(t, `"sample"`, unchanged.Header().Get("ETag"))
	require.Equal(t, 2, hits)
}
