package galleryreview

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestPrivateConfiguration(t *testing.T) {
	token := strings.Repeat("x", 48)
	disabled, err := New("", "", "")
	require.NoError(t, err)
	require.Nil(t, disabled)
	for _, addr := range []string{"", "localhost:8080", "192.0.2.3:8097", "100.64.1.1:0", "100.64.0.2:8080/path"} {
		_, err = New(addr, "gallery.test", token)
		require.ErrorIs(t, err, ErrInvalid)
	}
	_, err = New("100.64.1.1:1234", "gallery.test", "bad")
	require.ErrorIs(t, err, ErrInvalid)
	_, err = New("100.64.1.1:1234", "gallery.test\r\nX: bad", token)
	require.ErrorIs(t, err, ErrInvalid)
	_, err = New("100.64.1.1:1234", "gallery.test", token)
	require.NoError(t, err)
}

func TestGalleryDownstreamFailures(t *testing.T) {
	id := strings.Repeat("f", 64)
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/notes/cards":
			switch r.URL.Query().Get("kind") {
			case "people":
				http.Redirect(w, r, "/private", 302)
			case "places":
				http.Error(w, "secret", 401)
			default:
				_, _ = w.Write([]byte(`{"cards":[],"more":true,"cursor":""}`))
			}
		case "/api/notes/photos/" + id + "/card":
			http.Error(w, "missing", 404)
		case "/api/notes/photos/" + id + "/preview":
			w.Header().Set("Content-Length", "8388609")
			w.WriteHeader(200)
		default:
			t.Error("followed redirect or sent invalid input")
		}
	}))
	defer service.Close()
	c, err := New(strings.TrimPrefix(service.URL, "http://"), "gallery.test", strings.Repeat("x", 48))
	require.NoError(t, err)
	for _, kind := range []string{"all", "people", "places"} {
		_, err = c.Cards(t.Context(), kind, "", 31)
		require.ErrorIs(t, err, ErrUnavailable)
	}
	_, err = c.Card(t.Context(), id, "people")
	require.ErrorIs(t, err, ErrMissing)
	_, err = c.Preview(t.Context(), id, "")
	require.ErrorIs(t, err, ErrUnavailable)
	a := Action{ID: id, Revision: id, Kind: "people", Key: uuid.NewString(), Op: "undo"}
	require.ErrorIs(t, c.Apply(t.Context(), a), ErrInvalid)
	a.Target = a.Key
	require.ErrorIs(t, c.Apply(t.Context(), a), ErrInvalid)
	a.Op = "later"
	require.ErrorIs(t, c.Apply(t.Context(), a), ErrInvalid)
}
