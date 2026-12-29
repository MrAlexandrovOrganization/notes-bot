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

type coverageExchange struct {
	method, path, body string
	code               int
	reply              string
}

const galleryPeopleBase = "/mobile/v1/review/gallery/people/"

func galleryPeopleExchanges(t *testing.T) (http.Handler, func(coverageExchange, int)) {
	t.Helper()
	router, check := galleryExchanges(t, "people/")
	return router, func(e coverageExchange, want int) {
		t.Helper()
		check(e.path, e.body, e, want)
	}
}

func galleryExchanges(t *testing.T, prefix string) (http.Handler, func(string, string, coverageExchange, int)) {
	t.Helper()
	steps := make(chan coverageExchange, 1)
	router, token := coverageRouter(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case e := <-steps:
			body, err := io.ReadAll(r.Body)
			if err != nil || r.Method != e.method || r.RequestURI != "/api/notes/"+prefix+e.path || string(body) != e.body {
				t.Errorf("unexpected request %s %s", r.Method, r.RequestURI)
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
	check := func(path, body string, e coverageExchange, want int) {
		t.Helper()
		if e.code != 0 {
			steps <- e
		}
		res := mobileRequest(router, e.method, "/mobile/v1/review/gallery/"+prefix+path, token, body)
		require.Equal(t, want, res.Code)
		require.Empty(t, steps)
		require.Equal(t, "no-store", res.Header().Get("Cache-Control"))
		if want == 200 {
			require.JSONEq(t, e.reply, res.Body.String())
		} else {
			require.JSONEq(t, fmt.Sprintf(`{"error":%d}`, want), res.Body.String())
		}
	}
	return router, check
}

func TestGalleryPeopleClearMobile(t *testing.T) {
	router, check := galleryPeopleExchanges(t)
	input := galleryreview.ConfirmNone{RequestID: uuid.NewString()}
	for i := 1; i <= 128; i++ {
		input.Photos = append(input.Photos, galleryreview.PhotoRevision{ID: fmt.Sprintf("%064x", i), Revision: fmt.Sprintf("%064x", i+1)})
	}
	confirmed := false
	clear := galleryreview.ClearPhotos{ConfirmNone: input, Action: "none", Confirmed: &confirmed}
	payload := func() string {
		data, err := json.Marshal(clear)
		require.NoError(t, err)
		return string(data)
	}
	none := coverageExchange{"POST", "clear", payload(), 200, `{"count":128}`}
	require.Contains(t, none.body, `"confirmed":false`)
	require.NotContains(t, none.body, "source_id")
	require.Equal(t, 401, mobileRequest(router, "POST", galleryPeopleBase+"clear", "", none.body).Code)
	check(none, 200)
	check(none, 200)
	check(coverageExchange{method: "POST", path: "clear?confirmed=true", body: none.body}, 400)
	invalid := func(body string) { check(coverageExchange{method: "POST", path: "clear", body: body}, 400) }
	invalid(strings.Repeat(" ", 32<<10) + none.body)
	for _, change := range [][2]string{
		{input.RequestID, uuid.Nil.String()},
		{input.Photos[0].ID, input.Photos[1].ID},
		{input.Photos[0].Revision, "bad"},
		{`"revision":`, `"revision":"bad","revision":`},
		{`"none"`, `"remove"`},
		{`"none"`, `"delete"`},
		{`"none"`, `"remove","action":"none"`},
		{`"confirmed":false`, `"confirmed":false,"confirmed":true`},
		{`"confirmed":false`, `"confirmed":null`},
		{`"confirmed":false`, `"confirmed":"true"`},
		{`,"confirmed":false`, ""},
		{`"confirmed"`, `"Confirmed"`},
		{`"action"`, `"extra":1,"action"`},
	} {
		invalid(strings.Replace(none.body, change[0], change[1], 1))
	}
	clear.Photos = append(input.Photos, galleryreview.PhotoRevision{ID: strings.Repeat("f", 64), Revision: strings.Repeat("e", 64)})
	invalid(payload())
	clear.Photos = []galleryreview.PhotoRevision{}
	invalid(payload())
	clear.Photos = input.Photos[:1]
	clear.RequestID, clear.SourceID = uuid.NewString(), galleryreview.RetagSource(uuid.NewString())
	confirmed = true
	check(coverageExchange{"POST", "clear", payload(), 200, `{"count":1}`}, 200)
	clear.Action, clear.RequestID = "remove", uuid.NewString()
	remove := coverageExchange{"POST", "clear", payload(), 503, "private upstream failure"}
	for _, bad := range []string{`null`, `""`, `"bad"`, `"` + uuid.Nil.String() + `"`} {
		invalid(strings.Replace(remove.body, `"`+string(clear.SourceID)+`"`, bad, 1))
	}
	check(remove, 503)
	remove.code, remove.reply = 200, `{"count":1}`
	check(remove, 200)
	check(remove, 200)
	remove.reply = `{"count":0}`
	check(remove, 503)
	remove.code, remove.reply = 409, "private revision mismatch"
	check(remove, 409)
}

func TestGalleryPeopleUpdateMobile(t *testing.T) {
	_, check := galleryPeopleExchanges(t)
	const sample = `{"request_id":"11111111-1111-4111-8111-111111111111","photos":[{"id":"%s","revision":"%s"}],"action":"update","confirmed":true,%s}`
	payload := func(fields string) string {
		return fmt.Sprintf(sample, strings.Repeat("a", 64), strings.Repeat("b", 64), fields)
	}
	ids := make([]string, 101)
	for i := range ids {
		ids[i] = uuid.NewString()
	}
	fields := func(add, remove []string) string {
		a, err := json.Marshal(add)
		require.NoError(t, err)
		r, err := json.Marshal(remove)
		require.NoError(t, err)
		return fmt.Sprintf(`"add_ids":%s,"remove_ids":%s`, a, r)
	}
	for _, lists := range []string{
		fields(ids[:50], ids[50:100]), fields(ids[:1], []string{}), fields([]string{}, ids[50:52]),
	} {
		body := strings.Replace(payload(lists), "11111111-1111-4111-8111-111111111111", uuid.NewString(), 1)
		update := coverageExchange{"POST", "clear", body, 200, `{"count":1}`}
		check(update, 200)
		check(update, 200)
	}
	valid := fields(ids[:1], ids[1:2])
	check(coverageExchange{"POST", "clear", payload(valid), 409, "private conflict"}, 409)
	invalid := func(body string) { check(coverageExchange{method: "POST", path: "clear", body: body}, 400) }
	for _, lists := range []string{
		fields(nil, ids[:1]), fields(ids[:1], nil), fields([]string{}, []string{}),
		fields(ids[:51], ids[51:]), fields(ids[:50], ids[50:]),
		fields(ids[:2], ids[1:3]), fields([]string{ids[1], ids[1]}, []string{}),
		fields([]string{}, []string{ids[1], ids[1]}), fields([]string{"bad"}, ids[:1]),
		fields(ids[:1], []string{uuid.Nil.String()}),
		`"add_ids":["` + ids[0] + `"]`, `"remove_ids":["` + ids[0] + `"]`,
		valid + `,"source_id":"` + ids[2] + `"`, valid + `,"add_ids":[]`,
	} {
		invalid(payload(lists))
	}
	invalid(strings.Replace(payload(valid), `"update"`, `"none"`, 1))
	invalid(strings.Replace(payload(valid), `"update"`, `"remove","source_id":"`+ids[2]+`"`, 1))
}

func TestGalleryPeopleCoverageMobile(t *testing.T) {
	type exchange = coverageExchange
	const base = galleryPeopleBase
	const counts = `{"total":9,"assigned":2,"pending":3,"none":1,"unknown":1,"inapplicable":1,"skip":1,"memberships":11,"pending_faces":12,"suggested_none":2}`
	router, check := galleryPeopleExchanges(t)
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
