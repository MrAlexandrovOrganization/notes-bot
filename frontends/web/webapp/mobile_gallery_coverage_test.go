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
	const inbox = `{"total":12,"resolved":3,"hidden":1,"remaining":8,"grouped":2,"extra_faces":1,"suggested_none":1,"scan_pending":1,"scan_failed":1,"unverified_empty":1,"manual":1,"additional":2}`
	check(exchange{"GET", "inbox", "", 200, inbox}, 200)
	check(exchange{method: "GET", path: "inbox?x=1"}, 400)
	for _, bad := range []string{
		strings.Replace(inbox, `"hidden":1,`, "", 1),
		strings.Replace(inbox, `"total":12`, `"total":13`, 1),
		strings.Replace(inbox, `"manual":1`, `"manual":2`, 1),
		strings.Replace(inbox, `"additional":2`, `"additional":9`, 1),
		strings.Replace(inbox, `"scan_pending":1`, `"scan_pending":-1`, 1),
	} {
		check(exchange{"GET", "inbox", "", 200, bad}, 503)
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
	assign := galleryreview.AssignNoFaces{ConfirmNone: input, PersonIDs: []string{uuid.NewString(), uuid.NewString()}}
	encode := func() string {
		b, err := json.Marshal(assign)
		require.NoError(t, err)
		return string(b)
	}
	// The mobile route must preserve the order of both arrays on a retry.
	targets := make([]string, 50)
	for i := range targets {
		targets[i] = uuid.NewString()
	}
	retag := galleryreview.RetagPhotos{ConfirmNone: input, PersonIDs: targets}
	encodeRetag := func() string {
		data, err := json.Marshal(retag)
		require.NoError(t, err)
		return string(data)
	}
	add := exchange{"POST", "retag", encodeRetag(), 200, `{"count":128}`}
	require.NotContains(t, add.body, "source_id")
	check(add, 200)
	check(add, 200)
	require.Equal(t, 401, mobileRequest(router, "POST", base+"retag", "", add.body).Code)
	check(exchange{method: "POST", path: "retag?source_id=bad", body: add.body}, 400)
	invalidRetag := func(body string) { check(exchange{method: "POST", path: "retag", body: body}, 400) }
	invalidRetag(strings.Repeat(" ", 32<<10) + add.body)
	invalidRetag(strings.Replace(add.body, targets[0], targets[1], 1))
	invalidRetag(strings.Replace(add.body, targets[0], uuid.Nil.String(), 1))
	invalidRetag(strings.Replace(add.body, input.Photos[0].ID, input.Photos[1].ID, 1))
	invalidRetag(strings.Replace(add.body, input.Photos[0].Revision, "bad", 1))
	retag.PersonIDs = append(targets, uuid.NewString())
	invalidRetag(encodeRetag())
	retag.SourceID = galleryreview.RetagSource(targets[0])
	retag.PersonIDs = targets[1:3]
	invalidRetag(encodeRetag())
	retag.PersonIDs = targets[:1]
	invalidRetag(encodeRetag())
	retag.RequestID = uuid.NewString()
	retag.PersonIDs = targets[1:2]
	replace := exchange{"POST", "retag", encodeRetag(), 503, ""}
	for _, badSource := range []string{`null`, `""`, `"bad"`, `"` + uuid.Nil.String() + `"`, `"` + targets[2] + `","source_id":"` + targets[3] + `"`} {
		invalidRetag(strings.Replace(replace.body, `"`+targets[0]+`"`, badSource, 1))
	}
	check(replace, 503)
	replace.code, replace.reply = 200, `{"count":128}`
	check(replace, 200)
	check(replace, 200)
	replace.reply = `{"count":127}`
	check(replace, 503)
	replace.code, replace.reply = 409, "private conflict"
	check(replace, 409)
	tagged := exchange{"POST", "assign-no-faces", encode(), 200, `{"count":128}`}
	check(tagged, 200)
	check(tagged, 200)
	tagged.reply = `{"count":127}`
	check(tagged, 503)
	tagged.code = 409
	check(tagged, 409)
	for _, invalid := range [][]string{nil, {}, {"bad"}, {assign.PersonIDs[0], assign.PersonIDs[0]}, make([]string, 51)} {
		assign.PersonIDs = invalid
		check(exchange{method: "POST", path: "assign-no-faces", body: encode()}, 400)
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
		if reason, ok := strings.CutPrefix(q.Get("people"), "inbox_"); ok {
			p.InboxReason = reason
			ids := []string{}
			switch reason {
			case "grouped", "extra_faces":
				ids = append(ids, uuid.NewString())
				p.People.State, p.People.Values, p.People.IDs = "selected", []string{"Existing"}, []string{uuid.NewString()}
			case "manual":
				p.People.State = "later"
			case "no_faces":
				p.InboxReason = "unverified_empty"
			case "outside":
				p.InboxReason = "scan_pending"
			}
			p.PendingAlbumIDs = &ids
			if q.Get("tag") == "mixed" {
				p.InboxReason = "grouped"
				p.PendingAlbumIDs = nil
			}
		} else {
			switch q.Get("people") {
			case "unanswered":
				p.People.State = "unknown"
			case "pending":
				p.People.State = "later"
			case "assigned":
				// A confirmed face can exist without an explicit archive label.
				p.People.State = "empty"
			case "suggested_none", "unverified_empty", "scan_failed":
				p.People.State = "empty"
			case "skip", "unmarked":
				p.People.State, p.People.Skipped = "inapplicable", true
			case "none", "inapplicable", "unknown":
				p.People.State = galleryreview.AssignmentState(q.Get("people"))
			default:
				t.Error("unexpected people filter")
			}
		}
		if q.Get("tag") == "wrong" {
			p.People = empty
			p.People.State = "inapplicable"
			p.People.Skipped = q.Get("people") == "inapplicable"
		}
		_ = json.NewEncoder(w).Encode(galleryreview.ArchivePage{Photos: []galleryreview.Photo{p}, NextCursor: "another"})
	})
	for _, filter := range []string{"inbox_grouped", "inbox_extra_faces", "inbox_manual", "inbox_scan_pending", "inbox_scan_failed", "inbox_suggested_none", "inbox_unverified_empty", "inbox_no_faces", "inbox_outside", "assigned", "pending", "none", "unknown", "inapplicable", "skip", "suggested_none", "unverified_empty", "scan_failed", "unmarked", "unanswered"} {
		path := "/mobile/v1/review/gallery/archive?limit=1&cursor=next&people=" + filter
		res := mobileRequest(router, "GET", path, token, "")
		require.Equal(t, 200, res.Code, filter)
		var page galleryreview.ArchivePage
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &page))
		require.Len(t, page.Photos, 1)
		require.Equal(t, "another", page.NextCursor)
		if filter == "unanswered" {
			require.Equal(t, galleryreview.AssignmentState("unknown"), page.Photos[0].People.State)
		}
		require.Equal(t, filter == "skip" || filter == "unmarked", bool(page.Photos[0].People.Skipped))
		require.Equal(t, []string{"Place"}, page.Photos[0].Places.Values)
		if strings.HasPrefix(filter, "inbox_") {
			require.NotNil(t, page.Photos[0].PendingAlbumIDs)
			require.NotEmpty(t, page.Photos[0].InboxReason)
			res = mobileRequest(router, "GET", path+"&tag=mixed", token, "")
			require.Equal(t, 503, res.Code, filter)
		}
		if filter != "unmarked" {
			res = mobileRequest(router, "GET", path+"&tag=wrong", token, "")
			require.Equal(t, 503, res.Code, filter)
		}
	}
}

func TestGalleryScanQueuesMobileContinuation(t *testing.T) {
	rev := strings.Repeat("b", 64)
	empty := galleryreview.Assignment{Revision: rev, State: "empty", Values: []string{}, IDs: []string{}}
	photos := make([]galleryreview.Photo, 5)
	stamp := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for i := range photos {
		photos[i] = galleryreview.Photo{ID: fmt.Sprintf("%064x", i+1), Tags: []string{"Trip"}, People: empty, Places: empty}
		if i < 3 {
			photos[i].TakenAt = &stamp
		}
	}
	router, token := coverageRouter(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method != "GET" || r.URL.Path != "/api/notes/archive" || q.Get("limit") != "2" || q.Get("tag") != "Trip" {
			t.Error("lost archive filter")
			w.WriteHeader(500)
			return
		}
		switch q.Get("people") {
		case "suggested_none", "scan_failed", "unverified_empty":
		default:
			t.Error("lost scan queue")
			w.WriteHeader(500)
			return
		}
		var page galleryreview.ArchivePage
		switch q.Get("cursor") {
		case "":
			page = galleryreview.ArchivePage{Photos: photos[:2], NextCursor: "after_2"}
		case "after_2":
			page = galleryreview.ArchivePage{Photos: photos[2:4], NextCursor: "after_4"}
		case "after_4":
			page = galleryreview.ArchivePage{Photos: photos[4:]}
		case "reversed":
			page.Photos = []galleryreview.Photo{photos[1], photos[0]}
		case "unknown_first":
			page.Photos = []galleryreview.Photo{photos[4], photos[2]}
		case "duplicate":
			page.Photos = []galleryreview.Photo{photos[1], photos[1]}
		case "stuck":
			page = galleryreview.ArchivePage{Photos: photos[:2], NextCursor: "stuck"}
		case "empty":
			page = galleryreview.ArchivePage{Photos: []galleryreview.Photo{}}
		default:
			t.Error("unexpected cursor")
			w.WriteHeader(500)
			return
		}
		_ = json.NewEncoder(w).Encode(page)
	})
	for _, filter := range []string{"suggested_none", "unverified_empty", "scan_failed"} {
		path := "/mobile/v1/review/gallery/archive?limit=2&tag=Trip&people=" + filter + "&cursor="
		cursor := ""
		var got []string
		for i := range 3 {
			w := mobileRequest(router, "GET", path+cursor, token, "")
			require.Equal(t, 200, w.Code)
			var page galleryreview.ArchivePage
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &page))
			require.Equal(t, i == 2, page.NextCursor == "")
			for _, p := range page.Photos {
				got = append(got, p.ID)
			}
			cursor = page.NextCursor
		}
		require.Len(t, got, 5)
		for i, p := range photos {
			require.Equal(t, p.ID, got[i])
		}
		for _, bad := range []string{"reversed", "unknown_first", "duplicate", "stuck"} {
			require.Equal(t, 503, mobileRequest(router, "GET", path+bad, token, "").Code)
		}
		for _, extra := range []string{"&cursor=x", "&limit=1", "&tag=X", "&period=2026&period=2025"} {
			require.Equal(t, 400, mobileRequest(router, "GET", path+extra, token, "").Code)
		}
		require.JSONEq(t, `{"photos":[],"next_cursor":""}`, mobileRequest(router, "GET", path+"empty", token, "").Body.String())
	}
}
