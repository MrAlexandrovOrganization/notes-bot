package webapp

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestGalleryQuickAssignMobile(t *testing.T) {
	const prefix = "/mobile/v1/review/gallery/albums/"
	id, target, requestID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	revision, alias := strings.Repeat("a", 64), strings.Repeat("b", 64)
	source := `{"id":"` + id + `","revision":"` + revision + `"}`
	dest := strings.Replace(source, id, target, 1)
	get := id + "/suggestions?revision=" + revision
	input := `{"request_id":"` + requestID + `","albums":[` + source + `],"person_id":"` + alias + `"}`
	withDestination := strings.TrimSuffix(input, "}") + `,"destination":` + dest + "}"
	result := `{"album_id":"` + target + `","count":5,"confirmed":4,"unchanged":true}`
	choice := `{"person_id":"` + alias + `","matched_photos":5,"reference_photos":2,"confidence":"strong"}`
	suggestions := `{"album_id":"` + id + `","revision":"` + revision + `","total":5,"suggestions":[` + choice + `]}`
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
			if err != nil || r.Method != e.method || r.RequestURI != "/api/notes/albums/"+e.path || string(body) != e.body {
				t.Error("unexpected private request")
				w.WriteHeader(500)
				return
			}
			w.WriteHeader(e.code)
			_, _ = io.WriteString(w, e.reply)
		default:
			t.Error("unexpected extra request or fallback")
			w.WriteHeader(500)
		}
	})
	check := func(e exchange, want int) {
		t.Helper()
		if e.code != 0 {
			steps <- e
		}
		res := mobileRequest(router, e.method, prefix+e.path, token, e.body)
		require.Equal(t, want, res.Code, e.path)
		require.Empty(t, steps)
		require.Equal(t, "no-store", res.Header().Get("Cache-Control"))
		if want == 200 {
			require.JSONEq(t, e.reply, res.Body.String())
		} else {
			require.JSONEq(t, fmt.Sprintf(`{"error":%d}`, want), res.Body.String())
		}
	}
	for _, e := range []exchange{{"GET", get, "", 200, suggestions}, {"POST", "quick-assign", input, 200, result}} {
		require.Equal(t, 401, mobileRequest(router, e.method, prefix+e.path, "", e.body).Code)
		check(e, 200)
		for _, status := range []int{404, 409, 503} {
			e.code, e.reply = status, "private error"
			check(e, status)
		}
	}
	for _, path := range []string{id + "/suggestions", get + "&extra=x", get + "&revision=" + revision, strings.Replace(get, id, "bad", 1), strings.Replace(get, revision, "bad", 1), strings.Replace(get, revision, strings.ToUpper(revision), 1), get + "%xx"} {
		check(exchange{method: "GET", path: path}, 400)
	}
	for _, bad := range []string{
		"{}", input + "{}", strings.Replace(input, source, source+","+dest, 1),
		strings.Replace(input, source, "", 1), strings.Replace(input, id, "bad", 1),
		strings.Replace(input, requestID, uuid.Nil.String(), 1), strings.Replace(input, revision, "bad", 1),
		strings.Replace(input, alias, uuid.NewString(), 1), strings.Replace(input, alias, "", 1),
		strings.Replace(input, "person_id", "label", 1), strings.Replace(input, "person_id", "create_person_name", 1),
		strings.Replace(withDestination, target, "bad", 1), strings.Replace(withDestination, dest, "{}", 1), strings.Replace(withDestination, dest, "null", 1),
		strings.TrimSuffix(input, "}") + `,"replace_person_id":"` + revision + `"}`,
		strings.TrimSuffix(input, "}") + `,"label":"Лена"}`, strings.TrimSuffix(input, "}") + `,"create_person_name":"Лена"}`,
	} {
		check(exchange{method: "POST", path: "quick-assign", body: bad}, 400)
	}
	check(exchange{method: "POST", path: "quick-assign?x=1", body: input}, 400)
	for range 2 {
		check(exchange{"POST", "quick-assign", withDestination, 200, result}, 200)
	}
	for _, bad := range []string{"{}", strings.Replace(result, target, "bad", 1), strings.Replace(result, `"confirmed":4`, `"confirmed":6`, 1), strings.Replace(result, `"confirmed":4`, `"confirmed":null`, 1)} {
		check(exchange{"POST", "quick-assign", input, 200, bad}, 503)
	}
	empty := strings.Replace(suggestions, choice, "", 1)
	for _, good := range []string{strings.Replace(suggestions, "strong", "possible", 1), strings.Replace(empty, `"total":5`, `"total":1`, 1)} {
		check(exchange{"GET", get, "", 200, good}, 200)
	}
	for _, bad := range []string{
		"{}", strings.Replace(empty, "[]", "null", 1), strings.Replace(empty, `"total":5,`, "", 1),
		strings.Replace(empty, `"total":5`, `"total":-1`, 1), strings.Replace(suggestions, id, target, 1),
		strings.Replace(suggestions, revision, alias, 1), strings.Replace(suggestions, alias, id, 1),
		strings.Replace(suggestions, choice, choice+","+choice, 1), strings.Replace(suggestions, "strong", "weak", 1),
		strings.ReplaceAll(suggestions, ":5", ":1"), strings.Replace(suggestions, "matched_photos\":5", "matched_photos\":4", 1),
		strings.Replace(suggestions, "reference_photos\":2", "reference_photos\":1", 1),
	} {
		check(exchange{"GET", get, "", 200, bad}, 503)
	}
}

func TestGalleryQuickAssignInvalidatesSuggestions(t *testing.T) {
	const prefix = "/mobile/v1/review/gallery/albums/"
	id, revision, alias := uuid.NewString(), strings.Repeat("a", 64), strings.Repeat("b", 64)
	input := `{"request_id":"` + uuid.NewString() + `","albums":[{"id":"` + id + `","revision":"` + revision + `"}],"person_id":"` + alias + `"}`
	started := make(chan struct{})
	var reads atomic.Int32
	router, token := coverageRouter(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			_, _ = io.WriteString(w, `{"album_id":"`+id+`","count":5,"confirmed":5}`)
			return
		}
		if reads.Add(1) == 1 {
			close(started)
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
				t.Error("superseded read was not canceled")
			}
			return
		}
		w.WriteHeader(http.StatusConflict)
	})
	got := make(chan int, 1)
	go func() {
		got <- mobileRequest(router, "GET", prefix+id+"/suggestions?revision="+revision, token, "").Code
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("missing initial read")
	}
	require.Equal(t, 200, mobileRequest(router, "POST", prefix+"quick-assign", token, input).Code)
	require.Equal(t, 409, <-got)
	require.EqualValues(t, 2, reads.Load())
}
