package webapp

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"notes-bot/internal/galleryreview"
)

func TestGalleryAlbumsMobile(t *testing.T) {
	const path = "/mobile/v1/review/gallery/albums"
	secret := strings.Repeat("X", 48)
	id, target, revision, person := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	photo, key, proof, alias := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64), strings.Repeat("d", 64)
	ref := `{"photo_id":"` + photo + `","key":"` + key + `","revision":"","album_id":"` + id + `","proof":"` + proof + `"}`
	saved := strings.Replace(ref, `"revision":""`, `"revision":"`+revision+`"`, 1)
	moved := strings.Replace(ref, id, target, 1)
	box := `[0.2,0.3,0.8000001,0.4]`
	info := `{"id":"` + id + `","title":"Альбом ` + id[:6] + `","label":"Лена","person_id":"` + alias +
		`","count":13,"unconfirmed":1,"cover":{"photo_id":"` + photo + `","box":` + box + `}}`
	list := `{"albums":[` + info + `],"more":false,"scope":"archive","scanned":31,"pending":3}`
	page := `{"album":` + info + `,"faces":[{"id":"` + key + `","photo_id":"` + photo + `","box":` + box + `,"group_id":"` + id +
		`","status":"pending","ref":` + ref + `}],"people":[{"id":"` + alias + `","name":"Лена"}],"matches":{},"offset":12,"more":false,` +
		`"photos":[{"id":"` + photo + `","tags":[],"people":{"revision":"` + proof + `","values":["Вера"],"ids":["` + person +
		`"]},"places":{"revision":"` + proof + `","values":[],"ids":[]}}]}`
	confirm := `{"op":"confirm","album_id":"` + id + `","faces":[` + ref + `],"person_id":"` + alias + `"}`
	caption := `{"op":"confirm","album_id":"` + id + `","faces":[` + ref + `],"label":"Лена"}`
	reset := `{"op":"reset","album_id":"` + id + `","faces":[` + saved + `]}`
	move := `{"op":"move","album_id":"` + target + `","faces":[` + ref + `]}`
	split := `{"op":"split","faces":[` + ref + `]}`

	var calls atomic.Int32
	type exchange struct {
		method, suffix, body string
		code                 int
		reply                string
	}
	var next atomic.Pointer[exchange]
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		e := next.Swap(nil)
		if e == nil || r.Host != "photos.test" || r.Header.Get("Authorization") != "Bearer "+secret || r.Header.Get("Cookie") != "" ||
			r.Method != e.method || r.RequestURI != "/api/notes/albums"+e.suffix {
			t.Error("unexpected private request")
			w.WriteHeader(500)
			return
		}
		if e.method == "POST" {
			body, err := io.ReadAll(r.Body)
			if err != nil || string(body) != e.body || r.Header.Get("Content-Type") != "application/json" {
				t.Error("unexpected face action")
			}
		}
		w.WriteHeader(e.code)
		_, _ = io.WriteString(w, e.reply)
	}))
	defer server.Close()
	a := testApp(t)
	var err error
	a.Gallery, err = galleryreview.New(strings.TrimPrefix(server.URL, "http://"), "photos.test", secret)
	require.NoError(t, err)
	router := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	for _, suffix := range []string{"", "/" + id, "/marks", "/move"} {
		method := "GET"
		if suffix == "/marks" || suffix == "/move" {
			method = "POST"
		}
		require.Equal(t, 401, mobileRequest(router, method, path+suffix, "", "").Code)
	}
	for _, suffix := range []string{"?offset=-1", "?offset=10000001", "?offset=0&offset=1", "?offset=abc", "?limit=12", "/bad"} {
		require.Equal(t, 400, mobileRequest(router, "GET", path+suffix, token, "").Code, suffix)
	}
	for _, body := range []string{
		`{}`, confirm + `{}`, strings.Replace(confirm, alias, person, 1), strings.Replace(confirm, proof, "bad", 1),
		strings.Replace(reset, revision, photo, 1), strings.Replace(confirm, ref, ref+","+ref, 1),
		strings.Replace(confirm, `"op"`, `"label":"Лена","op"`, 1), strings.Replace(confirm, "confirm", "reset", 1),
		strings.Replace(confirm, `"op"`, `"vectors":[],"op"`, 1),
	} {
		require.Equal(t, 400, mobileRequest(router, "POST", path+"/marks", token, body).Code, body)
	}
	require.Equal(t, 409, mobileRequest(router, "POST", path+"/marks", token, strings.Replace(confirm, id, target, 1)).Code)
	for _, body := range []string{confirm, strings.Replace(move, "move", "split", 1), strings.Replace(split, "split", "move", 1),
		strings.Replace(split, "split", "merge", 1), strings.Replace(move, ref, ref+","+ref, 1)} {
		require.Equal(t, 400, mobileRequest(router, "POST", path+"/move", token, body).Code)
	}
	require.Zero(t, calls.Load())

	check := func(e exchange, want int, expected string) {
		t.Helper()
		next.Store(&e)
		resp := mobileRequest(router, e.method, path+strings.TrimSuffix(e.suffix, "?offset=0"), token, e.body)
		require.Nil(t, next.Load())
		require.Equal(t, want, resp.Code)
		require.Equal(t, "no-store", resp.Header().Get("Cache-Control"))
		require.NotContains(t, resp.Body.String(), secret)
		if expected != "" {
			require.JSONEq(t, expected, resp.Body.String())
		}
	}
	check(exchange{"GET", "?offset=0", "", 200, list}, 200, list)
	detail := "/" + id + "?offset=12"
	check(exchange{"GET", detail, "", 200, strings.Replace(page, `"status"`, `"vectors":["`+secret+`"],"status"`, 1)}, 200, page)
	answered := strings.Replace(page, `"places":{`, `"places":{"state":"unknown",`, 1)
	check(exchange{"GET", detail, "", 200, answered}, 200, answered)
	confirmed := strings.Replace(strings.Replace(page, ref, saved, 1), `"status":"pending"`, `"status":"confirmed","person_id":"`+alias+`","label":"Лена"`, 1)
	check(exchange{"GET", detail, "", 200, confirmed}, 200, confirmed)
	for _, e := range []exchange{
		{"POST", "/marks", confirm, 200, `{"faces":[` + saved + `],"label":"Лена"}`},
		{"POST", "/marks", caption, 200, `{"faces":[` + saved + `],"label":"Лена"}`},
		{"POST", "/marks", reset, 200, `{"faces":[` + ref + `],"label":""}`},
		{"POST", "/move", move, 200, `{"faces":[` + moved + `]}`},
		{"POST", "/move", split, 200, `{"faces":[` + moved + `]}`},
	} {
		check(e, 200, e.reply)
	}
	for _, bad := range []string{
		strings.Replace(page, box, "[0,0,1.1,1]", 1), strings.ReplaceAll(page, alias, person),
		strings.Replace(page, `"id":"`+alias+`"`, `"id":"`+person+`"`, 1),
		strings.Replace(page, ref, moved, 1), strings.Replace(page, `"tags":[]`, `"tags":null`, 1),
		strings.Replace(page, `"photos":[{"id":"`+photo, `"photos":[{"id":"`+key, 1),
	} {
		require.True(t, json.Valid([]byte(bad)))
		check(exchange{"GET", detail, "", 200, bad}, 503, "")
	}
	check(exchange{"GET", "?offset=60", "", 200, strings.Replace(list, info, info+","+info, 1)}, 503, "")
	check(exchange{"POST", "/move", move, 200, `{"faces":[` + ref + `]}`}, 503, "")
	check(exchange{"POST", "/marks", confirm, 200, `{"faces":[]}`}, 503, "")
	check(exchange{"POST", "/marks", confirm, 409, secret}, 409, "")
	check(exchange{"GET", detail, "", 404, secret}, 404, "")
	check(exchange{"POST", "/move", move, 401, secret}, 503, "")
}
