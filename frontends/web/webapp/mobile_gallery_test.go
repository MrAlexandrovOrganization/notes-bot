package webapp

import (
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"notes-bot/frontends/telegram/clients"
	"notes-bot/internal/galleryreview"
)

func TestGalleryMobile(t *testing.T) {
	a := testApp(t)
	core := newFakeCore()
	core.dirs["Tags/People"] = []clients.DirEntry{{Name: "Ирина А.md"}, {Name: "ignore.txt"}}
	a.Core = core
	router := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	const path = "/mobile/v1/review/gallery/"
	for _, endpoint := range []string{"cards", "card", "preview", "action", "archive", "directory"} {
		method := "GET"
		if endpoint == "action" {
			method = "POST"
		}
		require.Equal(t, 401, mobileRequest(router, method, path+endpoint, "", "").Code)
		require.Equal(t, 503, mobileRequest(router, method, path+endpoint, token, "").Code)
		web := httptest.NewRecorder()
		req := httptest.NewRequest(method, path+endpoint, nil)
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: a.signSession(newSessionID(), time.Now().Add(time.Hour))})
		a.NewRouter().ServeHTTP(web, req)
		require.Equal(t, 404, web.Code)
	}
	id, revision := strings.Repeat("a", 64), strings.Repeat("f", 64)
	cursor := revision + ":" + id + ":people"
	card := galleryreview.Card{ID: id, Revision: revision, Kind: "people", Date: "12-Aug-2026", Tags: []string{"Парк"}}
	var photo bytes.Buffer
	require.NoError(t, jpeg.Encode(&photo, image.NewRGBA(image.Rect(0, 0, 4, 4)), nil))
	secret := strings.Repeat("T", 48)
	update := galleryreview.Action{Key: uuid.NewString(), ID: id, Kind: "places", Revision: revision, Op: "answer", Value: `["Парк"]`}
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "photos.test" || r.Header.Get("Authorization") != "Bearer "+secret || r.Header.Get("Cookie") != "" {
			t.Error("wrong service credentials")
			http.Error(w, "denied", 403)
			return
		}
		switch r.URL.Path {
		case "/api/notes/cards":
			q := r.URL.Query()
			if q.Get("limit") != "31" || q.Get("kind") != "people" || q.Get("cursor") != cursor || len(q) != 3 {
				t.Error("unexpected query")
			}
			_ = json.NewEncoder(w).Encode(galleryreview.Page{Cards: []galleryreview.Card{card}, Suggestions: []string{"Кафе"}})
		case "/api/notes/photos/" + id + "/card":
			if r.URL.Query().Get("kind") != "people" {
				t.Error("wrong question")
			}
			_ = json.NewEncoder(w).Encode(card)
		case "/api/notes/photos/" + id + "/preview":
			if r.URL.Query().Get("size") == "small" {
				_, _ = w.Write(photo.Bytes())
			} else {
				_, _ = w.Write([]byte("private non-image"))
			}
		case "/api/notes/action":
			var got galleryreview.Action
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&got) != nil {
				t.Error("bad action request")
			}
			if reflect.DeepEqual(got, update) {
				_, _ = w.Write([]byte(`{"stored":true}`))
				return
			}
			http.Error(w, "private details", 409)
		default:
			t.Error("unexpected call")
			http.Error(w, "unavailable", 500)
		}
	}))
	defer service.Close()
	var err error
	a.Gallery, err = galleryreview.New(strings.TrimPrefix(service.URL, "http://"), "photos.test", secret)
	require.NoError(t, err)
	get := func(q string, status int) *httptest.ResponseRecorder {
		t.Helper()
		res := mobileRequest(router, "GET", path+q, token, "")
		require.Equal(t, status, res.Code)
		require.Contains(t, res.Header().Get("Cache-Control"), "no-store")
		require.NotContains(t, res.Body.String(), secret)
		require.NotContains(t, res.Body.String(), "private")
		return res
	}
	res := get("cards?kind=people&cursor="+cursor+"&unused=secret", 200)
	require.Contains(t, res.Body.String(), `"directory":["Ирина А"]`)
	require.Contains(t, res.Body.String(), `"tags":["Парк"]`)
	require.Contains(t, res.Body.String(), `"suggestions":["Кафе"]`)
	require.Contains(t, get("card?id="+id+"&kind=people", 200).Body.String(), revision)
	img := get("preview?id="+id+"&size=small", 200)
	require.Equal(t, "image/jpeg", img.Header().Get("Content-Type"))
	require.Equal(t, photo.Bytes(), img.Body.Bytes())
	get("preview?id="+id, 503)
	for _, q := range []string{"cards?kind=tags", "cards?cursor=abc", "cards?limit=102", "cards?limit=0", "preview?id=../../foo", "preview?id=" + id + "&size=original", "card?id=" + id + "&kind=tags"} {
		get(q, 400)
	}
	post := func(action galleryreview.Action, status int) {
		t.Helper()
		data, err := json.Marshal(action)
		require.NoError(t, err)
		res := mobileRequest(router, "POST", path+"action", token, string(data))
		require.Equal(t, status, res.Code)
		require.NotContains(t, res.Body.String(), "private")
	}
	post(update, 200)
	post(update, 200)
	changed := update
	changed.Value = "none"
	post(changed, 409)
	changed.Kind = "tags"
	post(changed, 400)
	require.Equal(t, 400, mobileRequest(router, "POST", path+"action", token, `{"host":"invalid"}`).Code)
}
