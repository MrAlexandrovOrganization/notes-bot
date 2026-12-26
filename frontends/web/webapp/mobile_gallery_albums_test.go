package webapp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"notes-bot/internal/diaryreview"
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
	for _, suffix := range []string{"", "/" + id, "/marks", "/move", "/assign"} {
		method := "GET"
		if suffix == "/marks" || suffix == "/move" || suffix == "/assign" {
			method = "POST"
		}
		require.Equal(t, 401, mobileRequest(router, method, path+suffix, "", "").Code)
	}
	for _, suffix := range []string{"?offset=-1", "?offset=10000001", "?offset=0&offset=1", "?offset=abc", "?limit=12", "/bad",
		"?pending=true", "/" + id + "?pending=1", "/" + id + "?pending=true&pending=true", "/" + id + "?offset=0&other=1"} {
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
	snapshot := strings.Repeat("e", 64)
	albumRef := `{"id":"` + id + `","revision":"` + snapshot + `"}`
	otherRef := strings.Replace(albumRef, id, target, 1)
	requestID := uuid.NewString()
	start := `{"request_id":"` + requestID + `","albums":[`
	choice := `,"person_id":"` + alias + `"`
	merge := start + albumRef + "," + otherRef + `]}`
	assign := start + albumRef + "," + otherRef + `]` + choice + `}`
	name := start + albumRef + `],"label":"Анна"}`
	previous := strings.Repeat("f", 64)
	replace := `,"replace_person_id":"` + previous + `"`
	one := start + albumRef + `]` + choice
	change := one + replace + `}`
	for _, body := range []string{
		`{}`, start + `]}`, start + albumRef + `]}`, strings.Replace(assign, otherRef, albumRef, 1),
		one + `,"replace_person_id":null}`, one + `,"replace_person_id":""}`,
		strings.Replace(change, previous, alias, 1), strings.Replace(change, previous, strings.ToUpper(previous), 1),
		strings.Replace(change, choice, "", 1), strings.Replace(change, choice, `,"label":"Анна"`, 1),
		strings.Replace(change, albumRef, albumRef+","+otherRef, 1),
		strings.Replace(assign, requestID, uuid.Nil.String(), 1), strings.Replace(assign, snapshot, strings.ToUpper(snapshot), 1),
		strings.Replace(assign, choice, choice+`,"label":"Анна"`, 1), strings.Replace(assign, alias, person, 1),
		strings.Replace(assign, choice, `,"person_id":null`, 1), strings.Replace(assign, choice, `,"label":""`, 1),
		strings.Replace(name, "Анна", strings.Repeat("Я", 49), 1), strings.Replace(assign, choice, `,"extra":[]`, 1),
	} {
		require.Equal(t, 400, mobileRequest(router, "POST", path+"/assign", token, body).Code, body)
	}
	require.Equal(t, 400, mobileRequest(router, "POST", path+"/assign?all=true", token, merge).Code)
	// One request can span several 12-face pages, with a different
	// signed reference for every selected photo in the same album.
	refs, savedRefs := make([]string, 129), make([]string, 129)
	for i := range refs {
		replaceIDs := strings.NewReplacer(photo, fmt.Sprintf("%064x", i+1), key, fmt.Sprintf("%064x", i+201), proof, fmt.Sprintf("%064x", i+401))
		refs[i], savedRefs[i] = replaceIDs.Replace(ref), replaceIDs.Replace(saved)
	}
	withKey := `"request_id":"` + requestID + `",`
	marks := func(n int, prefix string) string {
		return strings.Replace(strings.Replace(confirm, ref, strings.Join(refs[:n], ","), 1), "{", "{"+prefix, 1)
	}
	batch := marks(30, withKey)
	for _, invalid := range []string{
		marks(0, withKey), marks(13, ""), marks(129, withKey), marks(1, `"request_id":null,`), marks(1, `"request_id":"",`),
		strings.Replace(batch, requestID, uuid.Nil.String(), 1), strings.Replace(batch, requestID, "AAAAAAAA-AAAA-AAAA-AAAA-AAAAAAAAAAAA", 1),
		strings.Replace(batch, fmt.Sprintf("%064x", 30), fmt.Sprintf("%064x", 1), 1),
		strings.Replace(batch, fmt.Sprintf("%064x", 230), fmt.Sprintf("%064x", 201), 1),
		strings.Replace(batch, fmt.Sprintf("%064x", 430), "bad-proof", 1),
		batch + strings.Repeat(" ", (64<<10)+1-len(batch)),
	} {
		require.Equal(t, 400, mobileRequest(router, "POST", path+"/marks", token, invalid).Code)
	}
	mixed := strings.Replace(batch, refs[29], strings.Replace(refs[29], id, target, 1), 1)
	require.Equal(t, 409, mobileRequest(router, "POST", path+"/marks", token, mixed).Code)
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
	preview := `{"count":21,"existing_count":14,"duplicate_count":7,"confirmed":19,"album_id":"` + target + `","revision":"` + snapshot + `"}`
	for _, body := range []string{assign, change, merge, name} {
		check(exchange{"POST", "/preview", body, 200, preview}, 200, preview)
	}
	for _, bad := range []string{
		strings.Replace(preview, `"confirmed":19`, `"confirmed":22`, 1),
		strings.Replace(preview, `"confirmed":19`, `"confirmed":-1`, 1),
		strings.Replace(preview, `"existing_count":14`, `"existing_count":-1`, 1),
		strings.Replace(preview, `"duplicate_count":7`, `"duplicate_count":null`, 1),
		strings.Replace(preview, target, "invalid", 1), strings.Replace(preview, snapshot, "", 1),
	} {
		check(exchange{"POST", "/preview", assign, 200, bad}, 503, "")
	}
	check(exchange{"POST", "/preview", assign, 409, secret}, 409, "")
	check(exchange{"POST", "/preview", assign, 404, secret}, 404, "")
	dest := one + `,"destination":` + otherRef + `}`
	reply := `{"album_id":"` + target + `","count":21,"confirmed":19}`
	check(exchange{"POST", "/assign", dest, 200, reply}, 200, reply)
	check(exchange{"POST", "/assign", dest, 409, secret}, 409, "")
	require.Equal(t, 400, mobileRequest(router, "POST", path+"/assign", token, strings.Replace(dest, target, "bad", 1)).Code)
	require.Equal(t, 400, mobileRequest(router, "POST", path+"/preview", token, dest).Code)
	for _, n := range []int{1, 12, 30, 30, 128} {
		prefix := withKey
		if n == 12 {
			prefix = ""
		} else if n != 30 {
			prefix = strings.Replace(prefix, requestID, uuid.NewString(), 1)
		}
		reply := `{"faces":[` + strings.Join(savedRefs[:n], ",") + `],"label":"Лена"}`
		check(exchange{"POST", "/marks", marks(n, prefix), 200, reply}, 200, reply)
	}
	check(exchange{"POST", "/marks", batch, 409, secret}, 409, "")
	check(exchange{"POST", "/marks", batch, 200, `{"faces":[` + savedRefs[0] + `],"label":"Лена"}`}, 503, "")
	noChange := `{"album_id":"` + id + `","count":35,"confirmed":33,"unchanged":true}`
	check(exchange{"POST", "/assign", one + "}", 200, noChange}, 200, noChange)
	replaced := `{"album_id":"` + target + `","count":35,"confirmed":35,"unchanged":false}`
	check(exchange{"POST", "/assign", change, 200, replaced}, 200, replaced)
	check(exchange{"POST", "/assign", change, 409, secret}, 409, "")
	check(exchange{"GET", "?offset=0", "", 200, list}, 200, list)
	versioned := strings.Replace(info, `"count"`, `"revision":"`+snapshot+`","count"`, 1)
	withRevision := strings.Replace(list, info, versioned, 1)
	check(exchange{"GET", "?offset=0", "", 200, withRevision}, 200, withRevision)
	check(exchange{"GET", "?offset=0", "", 200, strings.Replace(withRevision, snapshot, "oops", 1)}, 503, "")
	pending := strings.Replace(strings.Replace(page, info, versioned, 1), `"offset":12`, `"offset":0`, 1)
	pendingPath := "/" + id + "?offset=0&pending=true"
	check(exchange{"GET", pendingPath, "", 200, pending}, 200, pending)
	check(exchange{"GET", pendingPath, "", 200, strings.Replace(pending, `"more":false`, `"more":true`, 1)}, 503, "")
	last := strings.Replace(strings.Replace(pending, `"count":13,"unconfirmed":1`, `"count":32,"unconfirmed":13`, 1), `"offset":0`, `"offset":12`, 1)
	check(exchange{"GET", "/" + id + "?offset=12&pending=true", "", 200, last}, 200, last)
	empty := `{"album":{"id":"` + id + `","title":"Альбом","label":"","count":13,"unconfirmed":0},"faces":[],"people":[],"matches":{},"offset":0,"more":false,"photos":[]}`
	check(exchange{"GET", pendingPath, "", 200, empty}, 200, empty)
	result := `{"album_id":"` + target + `","count":35,"confirmed":35}`
	for _, body := range []string{assign, assign, name, merge} {
		check(exchange{"POST", "/assign", body, 200, result}, 200, result)
	}
	check(exchange{"POST", "/assign", assign, 409, secret}, 409, "")
	check(exchange{"POST", "/assign", assign, 404, secret}, 404, "")
	for _, bad := range []string{strings.Replace(result, target, "bad", 1), strings.Replace(result, `"count":35`, `"count":0`, 1),
		strings.Replace(result, `"confirmed":35`, `"confirmed":36`, 1), strings.Replace(result, `,"confirmed":35`, "", 1)} {
		check(exchange{"POST", "/assign", assign, 200, bad}, 503, "")
	}
	detail := "/" + id + "?offset=12"
	check(exchange{"GET", detail, "", 200, strings.Replace(page, `"status"`, `"vectors":["`+secret+`"],"status"`, 1)}, 200, page)
	// The current person and a namesake are distinct options, and each
	// opaque ID must occur at most once.
	picker := `{"id":"` + alias + `","name":"Лена"}`
	two := strings.Replace(page, picker, picker+","+strings.Replace(picker, alias, previous, 1), 1)
	check(exchange{"GET", detail, "", 200, two}, 200, two)
	check(exchange{"GET", detail, "", 200, strings.Replace(two, previous, alias, 1)}, 503, "")
	answered := strings.Replace(page, `"places":{`, `"places":{"state":"unknown",`, 1)
	check(exchange{"GET", detail, "", 200, answered}, 200, answered)
	confirmed := strings.Replace(strings.Replace(page, ref, saved, 1), `"status":"pending"`, `"status":"confirmed","person_id":"`+alias+`","label":"Лена"`, 1)
	check(exchange{"GET", detail, "", 200, confirmed}, 200, confirmed)
	check(exchange{"GET", pendingPath, "", 200, strings.Replace(confirmed, `"offset":12`, `"offset":0`, 1)}, 503, "")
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

func TestGalleryAlbumsMobileRefillsDirectory(t *testing.T) {
	a := testApp(t)
	id, note := uuid.NewString(), uuid.NewString()
	store := directoryStore{directory: diaryreview.People{Names: []string{"Анна"}, IDs: map[string]string{"Анна": note}}}
	a.Core, a.Review = directoryCore{}, store
	const albums = "/mobile/v1/review/gallery/albums/"
	path := albums + id + "?offset=0&pending=true"
	empty := `{"album":{"id":"` + id + `","title":"Альбом","label":"","count":13,"unconfirmed":0},"faces":[],"people":[],"directory_available":false,"matches":{},"offset":0,"more":false,"photos":[]}`
	picker := `"people":[{"id":"` + strings.Repeat("a", 64) + `","name":"Анна"},{"id":"` + strings.Repeat("b", 64) + `","name":"Анна"}],"directory_available":true`
	ready := strings.Replace(empty, `"people":[],"directory_available":false`, picker, 1)
	var published atomic.Bool
	var calls atomic.Int32
	gallery := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.RequestURI {
		case "/api/notes/albums/" + id + "?offset=0&pending=true":
			if published.Load() {
				_, _ = io.WriteString(w, ready)
			} else {
				_, _ = io.WriteString(w, empty)
			}
		case "/api/notes/people/directory":
			data, err := io.ReadAll(r.Body)
			if err != nil || r.Method != "POST" || string(data) != `{"people":[{"id":"`+note+`","name":"Анна"}]}` {
				t.Error("unexpected directory publication")
			}
			published.Store(true)
			_, _ = io.WriteString(w, `{"stored":true}`)
		default:
			t.Error("unexpected request")
			http.NotFound(w, r)
		}
	}))
	defer gallery.Close()
	var err error
	a.Gallery, err = galleryreview.New(strings.TrimPrefix(gallery.URL, "http://"), "gallery.test", strings.Repeat("x", 48))
	require.NoError(t, err)
	router := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	check := func(body string, count int32) {
		resp := mobileRequest(router, "GET", path, token, "")
		require.Equal(t, 200, resp.Code)
		require.JSONEq(t, body, resp.Body.String())
		require.NotContains(t, resp.Body.String(), note)
		require.Equal(t, count, calls.Load())
	}
	check(ready, 3)
	check(ready, 4)
	published.Store(false)
	store.err = context.DeadlineExceeded
	a.Review = store
	check(empty, 5)
}
