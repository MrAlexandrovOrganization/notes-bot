package webapp

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"notes-bot/internal/galleryreview"
)

func coverageRouter(t *testing.T, handler http.HandlerFunc) (http.Handler, string) {
	t.Helper()
	const host = "photos.test"
	key := strings.Repeat("X", 48)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host || r.Header.Get("Authorization") != "Bearer "+key {
			t.Error("wrong private authorization")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	a := testApp(t)
	var err error
	a.Gallery, err = galleryreview.New(strings.TrimPrefix(server.URL, "http://"), host, key)
	require.NoError(t, err)
	return a.NewMobileRouter(), a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
}

func TestGalleryPeopleCoverageMobile(t *testing.T) {
	const base = "/mobile/v1/review/gallery/people/"
	const counts = `{"total":9,"assigned":2,"pending":3,"none":1,"unknown":1,"inapplicable":1,"skip":1,"memberships":11,"pending_faces":12,"suggested_none":2}`
	type exchange struct {
		method, path, body string
		code               int
		reply              string
	}
	steps := make(chan exchange, 1)
	router, token := coverageRouter(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case e := <-steps:
			body, err := io.ReadAll(r.Body)
			if err != nil || r.Method != e.method || r.RequestURI != "/api/notes/people/"+e.path || string(body) != e.body {
				t.Error("unexpected private request")
				w.WriteHeader(500)
				return
			}
			w.WriteHeader(e.code)
			_, _ = io.WriteString(w, e.reply)
		default:
			t.Error("unexpected upstream call")
			w.WriteHeader(500)
		}
	})
	check := func(e exchange, want int) {
		t.Helper()
		if e.code != 0 {
			steps <- e
		}
		res := mobileRequest(router, e.method, base+e.path, token, e.body)
		require.Equal(t, want, res.Code)
		require.Empty(t, steps)
		require.Equal(t, "no-store", res.Header().Get("Cache-Control"))
		if want == 200 {
			require.JSONEq(t, e.reply, res.Body.String())
		} else {
			require.JSONEq(t, fmt.Sprintf(`{"error":%d}`, want), res.Body.String())
		}
	}
	get := exchange{"GET", "coverage", "", 200, counts}
	check(get, 200)
	for _, bad := range []string{
		`{}`,
		strings.Replace(counts, `"total":9`, `"total":10`, 1),
		strings.Replace(counts, `"suggested_none":2`, `"suggested_none":4`, 1),
		strings.Replace(counts, `"none":1`, `"none":null`, 1),
		strings.Replace(counts, `"memberships":11`, `"memberships":-1`, 1),
		strings.Replace(counts, `"pending_faces":12,`, "", 1),
	} {
		get.reply = bad
		check(get, 503)
	}
	check(exchange{method: "GET", path: "coverage?x=1"}, 400)
	input := galleryreview.ConfirmNone{RequestID: uuid.NewString()}
	for i := 1; i <= 128; i++ {
		input.Photos = append(input.Photos, galleryreview.PhotoRevision{ID: fmt.Sprintf("%064x", i), Revision: fmt.Sprintf("%064x", i+1)})
	}
	marshal := func() string {
		b, err := json.Marshal(input)
		require.NoError(t, err)
		return string(b)
	}
	post := exchange{"POST", "confirm-none", marshal(), 200, `{"count":128}`}
	for _, e := range []exchange{get, post} {
		res := mobileRequest(router, e.method, base+e.path, "", e.body)
		require.Equal(t, 401, res.Code)
	}
	check(post, 200)
	check(post, 200)
	post.reply = `{"count":127}`
	check(post, 503)
	post.code, post.reply = 409, "internal error"
	check(post, 409)
	check(exchange{method: "POST", path: "confirm-none?x=1", body: marshal()}, 400)
	bad := func(body string) { check(exchange{method: "POST", path: "confirm-none", body: body}, 400) }
	bad(strings.Repeat(" ", 32<<10) + marshal())
	bad(strings.Replace(marshal(), `"photos"`, `"person_id":"x","photos"`, 1))
	bad(strings.Replace(marshal(), input.RequestID, "no-uuid", 1))
	input.Photos = append(input.Photos, galleryreview.PhotoRevision{ID: strings.Repeat("a", 64), Revision: strings.Repeat("b", 64)})
	bad(marshal())
	input.Photos = input.Photos[:2]
	input.Photos[1] = input.Photos[0]
	bad(marshal())
	input.Photos = input.Photos[:1]
	input.Photos[0].Revision = ""
	bad(marshal())
	input.Photos = nil
	bad(marshal())
}

func TestGalleryPeopleArchiveFiltersMobile(t *testing.T) {
	rev := strings.Repeat("b", 64)
	empty := galleryreview.Assignment{Revision: rev, State: "empty", Values: []string{}, IDs: []string{}}
	router, token := coverageRouter(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method != "GET" || r.URL.Path != "/api/notes/archive" || q.Get("limit") != "1" || q.Get("cursor") != "next" {
			t.Error("lost archive query")
			w.WriteHeader(500)
			return
		}
		p := galleryreview.Photo{ID: strings.Repeat("a", 64), Tags: []string{"Other"}, People: empty, Places: empty}
		p.Places.State, p.Places.Values, p.Places.IDs = "selected", []string{"Place"}, []string{uuid.NewString()}
		switch q.Get("people") {
		case "pending":
			p.People.State = "later"
		case "assigned":
			// A confirmed face can exist without an explicit archive label.
			p.People.State = "empty"
		case "suggested_none":
			p.People.State = "empty"
		case "skip", "unmarked":
			p.People.State, p.People.Skipped = "inapplicable", true
		case "none", "inapplicable", "unknown":
			p.People.State = galleryreview.AssignmentState(q.Get("people"))
		default:
			t.Error("unexpected people filter")
		}
		if q.Get("tag") == "wrong" {
			p.People = empty
			p.People.State = "inapplicable"
			p.People.Skipped = q.Get("people") == "inapplicable"
		}
		_ = json.NewEncoder(w).Encode(galleryreview.ArchivePage{Photos: []galleryreview.Photo{p}, NextCursor: "another"})
	})
	for _, filter := range []string{"assigned", "pending", "none", "unknown", "inapplicable", "skip", "suggested_none", "unmarked"} {
		path := "/mobile/v1/review/gallery/archive?limit=1&cursor=next&people=" + filter
		res := mobileRequest(router, "GET", path, token, "")
		require.Equal(t, 200, res.Code, filter)
		var page galleryreview.ArchivePage
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &page))
		require.Len(t, page.Photos, 1)
		require.Equal(t, "another", page.NextCursor)
		require.Equal(t, filter == "skip" || filter == "unmarked", bool(page.Photos[0].People.Skipped))
		require.Equal(t, []string{"Place"}, page.Photos[0].Places.Values)
		if filter != "unmarked" {
			res = mobileRequest(router, "GET", path+"&tag=wrong", token, "")
			require.Equal(t, 503, res.Code, filter)
		}
	}
}
