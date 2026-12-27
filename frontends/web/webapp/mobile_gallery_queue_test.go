package webapp

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestGalleryAlbumQueueMobile(t *testing.T) {
	const prefix = "/mobile/v1/review/gallery/albums/"
	id, request, target := uuid.NewString(), uuid.NewString(), uuid.NewString()
	rev, alias, guard := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	cursor1, cursor2 := rev+":"+id, rev+":"+target
	album := fmt.Sprintf(`{"revision":"%s","id":"%s","title":"Album","label":"","count":3,"unconfirmed":3}`, rev, id)
	hint := fmt.Sprintf(`{"person_id":"%s","matched_photos":3,"reference_photos":2,"confidence":"possible","suggestion_revision":"%s"}`, alias, guard)
	suggested := strings.TrimSuffix(album, "}") + `,"suggestion":` + hint + `}`
	page := func(section, contents, next string) string {
		end := ""
		if next != "" {
			end = `,"next_cursor":"` + next + `"`
		}
		return fmt.Sprintf(`{"section":"%s","albums":[%s]%s}`, section, contents, end)
	}
	type expectation struct {
		method, path, body string
		status             int
		reply              string
	}
	calls := make(chan expectation, 1)
	router, token := coverageRouter(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case e := <-calls:
			data, err := io.ReadAll(r.Body)
			if err != nil || r.Method != e.method || r.RequestURI != "/api/notes/albums/"+e.path || string(data) != e.body {
				t.Error("wrong private request")
				w.WriteHeader(500)
				return
			}
			w.WriteHeader(e.status)
			_, _ = io.WriteString(w, e.reply)
		default:
			t.Error("unexpected request")
			w.WriteHeader(500)
		}
	})
	check := func(path, body string, code int, reply string, want int) {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		if code != 0 {
			calls <- expectation{method, path, body, code, reply}
		}
		res := mobileRequest(router, method, prefix+path, token, body)
		require.Equal(t, want, res.Code, path)
		require.Empty(t, calls)
		require.Equal(t, "no-store", res.Header().Get("Cache-Control"))
		if want == 200 {
			require.JSONEq(t, reply, res.Body.String())
		} else {
			require.JSONEq(t, fmt.Sprintf(`{"error":%d}`, want), res.Body.String())
		}
	}
	const first = "queue?section=suggestions"
	second := "queue?cursor=" + url.QueryEscape(cursor1) + "&section=suggestions"
	third := "queue?cursor=" + url.QueryEscape(cursor2) + "&section=suggestions"
	require.Equal(t, 401, mobileRequest(router, "GET", prefix+first, "", "").Code)
	check(first, "", 200, page("suggestions", suggested, cursor1), 200)
	check(second, "", 200, page("suggestions", "", cursor2), 200)
	check(third, "", 200, page("suggestions", strings.Replace(suggested, id, uuid.NewString(), 1), ""), 200)
	check("queue?section=dismissed", "", 200, page("dismissed", suggested, ""), 200)
	check("queue?section=unnamed", "", 200, page("unnamed", album, ""), 200)
	named := strings.Replace(strings.Replace(album, `"label":""`, `"label":"Example"`, 1), `"unconfirmed":3`, `"unconfirmed":1`, 1)
	check("queue?section=named", "", 200, page("named", named, ""), 200)
	for _, path := range []string{"queue", "queue?section=all", first + "&cursor=", first + "&cursor=bad", first + "&section=named", first + "&unknown=x", second + "&cursor=bad", first + "&cursor=" + url.QueryEscape(rev+":"+uuid.Nil.String())} {
		check(path, "", 0, "", 400)
	}
	for _, reply := range []string{
		page("suggestions", "", cursor1), page("suggestions", "", "malformed"), page("unnamed", album, ""), page("suggestions", album, ""),
		page("suggestions", suggested+","+suggested, ""), page("suggestions", strings.Replace(suggested, alias, id, 1), ""),
		page("suggestions", strings.Replace(suggested, guard, "", 1), ""), page("suggestions", strings.Replace(suggested, "possible", "weak", 1), ""),
		page("suggestions", strings.Replace(suggested, `"matched_photos":3`, `"matched_photos":1`, 1), ""), page("suggestions", strings.Replace(suggested, `"reference_photos":2`, `"reference_photos":1`, 1), ""),
	} {
		check(second, "", 200, reply, 503)
	}
	check("queue?section=named", "", 200, page("named", album, ""), 503)
	check("queue?section=unnamed", "", 200, page("unnamed", suggested, ""), 503)
	check("queue?section=unnamed", "", 200, page("unnamed", named, ""), 503)
	for _, code := range []int{404, 409, 503} {
		check(second, "", code, "private", code)
	}
	const decision = "suggestion-decision"
	dismiss := fmt.Sprintf(`{"request_id":"%s","album_id":"%s","revision":"%s","person_id":"%s","suggestion_revision":"%s","action":"dismiss"}`, request, id, rev, alias, guard)
	require.Equal(t, 401, mobileRequest(router, "POST", prefix+decision, "", dismiss).Code)
	for range 2 {
		check(decision, dismiss, 200, `{"dismissed":true}`, 200)
	}
	restore := strings.Replace(strings.Replace(dismiss, "dismiss", "restore", 1), request, uuid.NewString(), 1)
	check(decision, restore, 200, `{"dismissed":false}`, 200)
	for _, bad := range []string{"{}", strings.Replace(dismiss, request, id+"!", 1), strings.Replace(dismiss, alias, id, 1), strings.Replace(dismiss, guard, "", 1), strings.Replace(dismiss, "dismiss", "confirm", 1)} {
		check(decision, bad, 0, "", 400)
	}
	check(decision+"?bad=x", dismiss, 0, "", 400)
	check(decision, dismiss, 409, "stale", 409)
	check(decision, dismiss, 200, `{"dismissed":false}`, 503)
	check(decision, restore, 200, `{}`, 503)
	quick := fmt.Sprintf(`{"request_id":"%s","albums":[{"id":"%s","revision":"%s"}],"person_id":"%s","suggestion_revision":"%s"}`, uuid.NewString(), id, rev, alias, guard)
	check("quick-assign", quick, 409, "stale", 409)
	check("quick-assign", quick, 200, fmt.Sprintf(`{"album_id":"%s","count":5,"confirmed":5}`, target), 200)
	check("assign", quick, 0, "", 400)
	check("preview", quick, 0, "", 400)
	for _, bad := range []string{`null`, `""`, `"bad"`} {
		check("quick-assign", strings.Replace(quick, `"`+guard+`"`, bad, 1), 0, "", 400)
	}
}
