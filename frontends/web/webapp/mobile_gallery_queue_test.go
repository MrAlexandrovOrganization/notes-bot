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

// Only requests expected to reach Gallery have an upstream status code.
func newAlbumQueueCheck(t *testing.T) func(path, body string, code int, reply string, want int) {
	t.Helper()
	const prefix = "/mobile/v1/review/gallery/albums/"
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
	return func(path, body string, code int, reply string, want int) {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		if code > 0 {
			calls <- expectation{method, path, body, code, reply}
		}
		session := token
		if want == http.StatusUnauthorized {
			session = ""
		}
		res := mobileRequest(router, method, prefix+path, session, body)
		require.Equal(t, want, res.Code, path)
		require.Empty(t, calls)
		require.Equal(t, "no-store", res.Header().Get("Cache-Control"))
		if want == 200 {
			require.JSONEq(t, reply, res.Body.String())
		} else {
			require.JSONEq(t, fmt.Sprintf(`{"error":%d}`, want), res.Body.String())
		}
	}
}

func TestGalleryAlbumQueueMobile(t *testing.T) {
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
	check := newAlbumQueueCheck(t)
	const first = "queue?section=suggestions"
	second := "queue?cursor=" + url.QueryEscape(cursor1) + "&section=suggestions"
	third := "queue?cursor=" + url.QueryEscape(cursor2) + "&section=suggestions"
	check(first, "", 0, "", 401)
	for _, progress := range []string{`{}`, `{"total":2}`, `{"ready":0}`, `{"ready":-1,"total":2}`, `{"ready":2,"total":1}`, `{"ready":0,"total":null}`} {
		check(first, "", 200, strings.TrimSuffix(page("suggestions", "", ""), "}")+`,"preparation":`+progress+"}", 503)
	}
	check("queue?section=named", "", 200, `{"section":"named","albums":[],"preparation":{"ready":0,"total":1}}`, 503)
	allowed := strings.TrimSuffix(suggested, "}") + `,"can_confirm_none":true}`
	check(first, "", 200, page("suggestions", allowed, ""), 200)
	for _, counts := range []string{`"count":3,"unconfirmed":2`, `"count":129,"unconfirmed":129`} {
		bad := strings.Replace(album, `"count":3,"unconfirmed":3`, counts, 1)
		check("queue?section=unnamed", "", 200, page("unnamed", strings.TrimSuffix(bad, "}")+`,"can_confirm_none":true}`, ""), 503)
	}
	check(first, "", 200, page("suggestions", suggested, cursor1), 200)
	for _, section := range []string{"suggestions", "dismissed"} {
		scoped := "person_id=" + alias + "&section=" + section
		for _, query := range []string{"section=" + section, scoped + "&singletons=1"} {
			for _, progress := range []string{`{"ready":0,"total":0}`, `{"ready":0,"total":4}`, `{"ready":4,"total":4}`} {
				data := strings.TrimSuffix(page(section, "", cursor1), "}") + `,"preparation":` + progress + "}"
				check("queue?"+query, "", 200, data, 200)
			}
			data := strings.TrimSuffix(page(section, suggested, ""), "}") + `,"preparation":{"ready":2,"total":4}}`
			check("queue?"+query, "", 200, data, 200)
		}
		check("queue?"+scoped, "", 200, page(section, suggested, ""), 200)
		check("queue?"+scoped+"&singletons=1", "", 200, page(section, "", cursor1), 200)
		next := "queue?cursor=" + url.QueryEscape(cursor1) + "&" + scoped + "&singletons=1"
		check(next, "", 200, page(section, suggested, ""), 200)
		check(next, "", 409, "cursor expired", 409)
		check(next, "", 200, page(section, strings.Replace(suggested, alias, rev, 1), ""), 503)
	}
	for _, query := range []string{"section=hidden", "section=unnamed", "section=named", "section=suggestions&person_id=" + alias, "section=dismissed&extra=x"} {
		check("queue?"+query+"&person_id="+alias, "", 0, "", 400)
	}
	for _, bad := range []string{"", id, strings.ToUpper(alias), alias[:63]} {
		check(first+"&person_id="+bad, "", 0, "", 400)
	}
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
	check(decision, dismiss, 0, "", 401)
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

func TestGalleryAlbumDecisionMobile(t *testing.T) {
	check := newAlbumQueueCheck(t)
	id, request, undo, noPeople := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	rev := strings.Repeat("a", 64)
	const hidden = "queue?section=hidden"
	const route = "decision"
	album := fmt.Sprintf(`{"revision":"%s","id":"%s","title":"Album","label":"","count":3,"unconfirmed":3}`, rev, id)
	page := func(item string) string { return `{"section":"hidden","albums":[` + item + `]}` }
	check(hidden, "", 0, "", 401)
	check(hidden, "", 200, page(""), 200)
	for _, action := range []string{"ignore", "none"} {
		item := fmt.Sprintf(`%s,"decision":{"action":"%s","decision_id":"%s"}}`, strings.TrimSuffix(album, "}"), action, request)
		check(hidden, "", 200, page(item), 200)
		check("queue?section=unnamed", "", 200, strings.Replace(page(item), "hidden", "unnamed", 1), 503)
		for _, bad := range []string{
			album,
			strings.Replace(item, action, "restore", 1),
			strings.Replace(item, request, uuid.Nil.String(), 1),
			strings.Replace(item, `"unconfirmed":3`, `"unconfirmed":1`, 1),
			strings.TrimSuffix(item, "}") + `,"suggestion":{}}`,
		} {
			check(hidden, "", 200, page(bad), 503)
		}
	}
	command := func(key, action string) string {
		return fmt.Sprintf(`{"request_id":"%s","album_id":"%s","revision":"%s","action":"%s"`, key, id, rev, action)
	}
	ignore, none := command(request, "ignore")+"}", command(noPeople, "none")+"}"
	restore := command(undo, "restore") + `,"decision_id":"` + request + `"}`
	receipt := command(request, "ignore") + `,"count":3}`
	check(route, ignore, 0, "", 401)
	check(route, ignore, 200, `{"request_id":`, 503)
	for range 2 {
		check(route, ignore, 200, receipt, 200)
	}
	check(route, command(request, "none")+"}", 409, "changed intent", 409)
	check(route, command(request, "restore")+`,"decision_id":"`+request+`"}`, 409, "reused request", 409)
	check(route, restore, 200, command(undo, "restore")+`,"count":3}`, 200)
	check(route, none, 200, command(noPeople, "none")+`,"count":3}`, 200)
	for _, code := range []int{404, 409, 503} {
		check(route, none, code, "private details", code)
	}
	for _, bad := range []string{
		"{}", strings.Replace(ignore, request, uuid.Nil.String(), 1), strings.Replace(ignore, id, "broken", 1), strings.Replace(ignore, rev, "bad", 1), command(request, "skip") + "}", command(undo, "restore") + "}",
		command(request, "ignore") + `,"person_id":"irrelevant"}`, command(request, "none") + `,"decision_id":"` + undo + `"}`, command(request, "ignore") + `,"decision_id":null}`, command(request, "ignore") + `,"decision_id":""}`, strings.Replace(restore, request, "bad", 1),
	} {
		check(route, bad, 0, "", 400)
	}
	check(route+"?force=1", none, 0, "", 400)
	for _, bad := range []string{
		"{}",
		strings.Replace(receipt, request, undo, 1),
		strings.Replace(receipt, id, undo, 1),
		strings.Replace(receipt, rev, strings.Repeat("b", 64), 1),
		strings.Replace(receipt, "ignore", "none", 1),
		strings.Replace(receipt, `"count":3`, `"count":0`, 1),
	} {
		check(route, ignore, 200, bad, 503)
	}
}

func TestGalleryAlbumConfirmNoneMobile(t *testing.T) {
	check := newAlbumQueueCheck(t)
	const route = "decision"
	prefix := fmt.Sprintf(`{"request_id":"%s","album_id":"%s","revision":"%s","action":"confirm_none"`, uuid.NewString(), uuid.NewString(), strings.Repeat("a", 64))
	body := prefix + "}"
	check(route, body, 0, "", 401)
	check(route, prefix+`,"decision_id":"`+uuid.NewString()+`"}`, 0, "", 400)
	for _, count := range []int{1, 128, 128} {
		check(route, body, 200, fmt.Sprintf(`%s,"count":%d}`, prefix, count), 200)
	}
	for _, count := range []int{0, 129} {
		check(route, body, 200, fmt.Sprintf(`%s,"count":%d}`, prefix, count), 503)
	}
	check(route, body, 200, strings.Replace(prefix, "confirm_none", "none", 1)+`,"count":1}`, 503)
	check(route, body, 409, "changed", 409)
}

func TestGallerySingletonSuggestionsMobile(t *testing.T) {
	check := newAlbumQueueCheck(t)
	id, rev, person := uuid.NewString(), strings.Repeat("a", 64), strings.Repeat("b", 64)
	hint := fmt.Sprintf(`{"person_id":"%s","matched_photos":1,"reference_photos":2,"confidence":"strong"}`, person)
	detail := id + "/suggestions?revision=" + rev
	reply := fmt.Sprintf(`{"album_id":"%s","revision":"%s","total":1,"suggestions":[%s]}`, id, rev, hint)
	const opt = "&singletons=1"
	check(detail, "", 200, reply, 503)
	check(detail+opt, "", 200, reply, 200)
	token := strings.Repeat("c", 64)
	withToken := strings.Replace(reply, hint, strings.TrimSuffix(hint, "}")+`,"suggestion_revision":"`+token+`"}`, 1)
	check(detail+opt, "", 200, withToken, 200)
	for _, bad := range []string{"", "bad", strings.ToUpper(token)} {
		check(detail+opt, "", 200, strings.Replace(withToken, token, bad, 1), 503)
	}
	check(detail+opt, "", 200, strings.Replace(withToken, rev, person, 1), 503)
	check(detail+opt, "", 200, strings.Replace(reply, `"reference_photos":2`, `"reference_photos":1`, 1), 503)
	check(detail+opt, "", 409, "", 409)
	queued := strings.TrimSuffix(hint, "}") + `,"suggestion_revision":"` + rev + `"}`
	album := fmt.Sprintf(`{"revision":"%s","id":"%s","title":"Album","label":"","count":1,"unconfirmed":1,"suggestion":%s}`, rev, id, queued)
	for _, section := range []string{"suggestions", "dismissed"} {
		path := "queue?section=" + section
		page := fmt.Sprintf(`{"section":"%s","albums":[%s]}`, section, album)
		check(path, "", 200, page, 503)
		check(path+opt, "", 200, page, 200)
		check(path+opt, "", 200, strings.Replace(page, queued, hint, 1), 503)
		check(path+opt, "", 200, strings.Replace(page, `"matched_photos":1`, `"matched_photos":2`, 1), 503)
		check("queue?cursor="+url.QueryEscape(rev+":"+uuid.NewString())+"&section="+section+opt, "", 200, page, 200)
	}
	for _, path := range []string{detail, "queue?section=suggestions"} {
		for _, suffix := range []string{"&singletons=", "&singletons=true", "&singletons=0", opt + opt, opt + "&extra=1"} {
			check(path+suffix, "", 0, "", 400)
		}
	}
	for _, section := range []string{"named", "unnamed", "hidden"} {
		check("queue?section="+section+opt, "", 0, "", 400)
	}
}

func TestGalleryAlreadyBoundReceiptMobile(t *testing.T) {
	check := newAlbumQueueCheck(t)
	id, request, target := uuid.NewString(), uuid.NewString(), uuid.NewString()
	rev, alias, guard := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	plain := fmt.Sprintf(`{"request_id":"%s","albums":[{"id":"%s","revision":"%s"}],"person_id":"%s"}`, request, id, rev, alias)
	quick := strings.TrimSuffix(plain, "}") + `,"suggestion_revision":"` + guard + `"}`
	pinned := strings.Replace(quick, `"suggestion_revision"`, fmt.Sprintf(`"destination":{"id":"%s","revision":"%s"},"suggestion_revision"`, target, rev), 1)
	receipt := fmt.Sprintf(`{"request_id":"%s","source_id":"%s","source_revision":"%s","person_id":"%s"}`, request, id, rev, alias)
	result := fmt.Sprintf(`{"album_id":"%s","count":400,"confirmed":398,"unchanged":true}`, target)
	ack := strings.TrimSuffix(result, "}") + `,"receipt":` + receipt + `}`
	const route = "quick-assign"
	for range 2 {
		check(route, quick, 200, ack, 200)
	}
	check(route, pinned, 200, ack, 200)
	check(route, pinned, 200, strings.Replace(ack, target, uuid.NewString(), 1), 503)
	check(route, quick, 409, "source changed", 409)
	check("assign", plain, 200, result, 200)
	check("assign", plain, 200, ack, 503)
	check(route, plain, 200, ack, 503)
	for _, bad := range []string{
		result, strings.Replace(ack, receipt, "null", 1), strings.Replace(ack, receipt, "{}", 1),
		strings.Replace(ack, request, uuid.NewString(), 1), strings.Replace(ack, id, uuid.NewString(), 1),
		strings.Replace(ack, rev, guard, 1), strings.Replace(ack, alias, guard, 1),
		strings.Replace(ack, target, id, 1), strings.Replace(ack, "true", "false", 1),
		strings.Replace(ack, `"confirmed":398`, `"confirmed":0`, 1),
	} {
		check(route, quick, 200, bad, 503)
	}
}

func TestGalleryAlbumQueueRankedReview(t *testing.T) {
	check := newAlbumQueueCheck(t)
	const path = "queue?section=review&singletons=1"
	alias, rev := strings.Repeat("b", 64), strings.Repeat("a", 64)
	album := func(extra string) string {
		return fmt.Sprintf(`{"revision":"%s","id":"%s","title":"Album","label":"","count":1,"unconfirmed":1,"can_confirm_none":true,%s}`, rev, uuid.NewString(), extra)
	}
	page := func(rows ...string) string {
		return `{"section":"review","preparation":{"ready":3,"total":4},"albums":[` + strings.Join(rows, ",") + `]}`
	}
	weak := album(fmt.Sprintf(`"review_state":"weak","similarity":0,"suggestion":{"person_id":"%s","matched_photos":1,"reference_photos":1,"confidence":"weak","suggestion_revision":"%s"}`, alias, rev))
	strong := album(fmt.Sprintf(`"review_state":"qualified","similarity":0.83,"suggestion":{"person_id":"%s","matched_photos":1,"reference_photos":2,"confidence":"strong","suggestion_revision":"%s"}`, alias, rev))
	manual, pending := album(`"review_state":"no_evidence"`), album(`"review_state":"pending"`)
	check(path, "", 200, page(strong, weak, manual, pending), 200)
	check("queue?section=review", "", 0, "", 400)
	scope := "queue?person_id=" + alias + "&section=review&singletons=1"
	check(scope, "", 200, page(weak), 200)
	check(scope, "", 200, page(pending), 503)
	check(scope, "", 200, page(strings.Replace(weak, alias, rev, 1)), 503)
	for _, bad := range []string{
		strings.Replace(weak, `"similarity":0`, `"similarity":1.1`, 1),
		strings.Replace(weak, `"similarity":0,`, "", 1),
		strings.Replace(weak, "weak", "pending", 1),
		strings.Replace(weak, "weak", "qualified", 1),
		album(`"review_state":"no_evidence","similarity":0`),
		album(`"review_state":"unknown"`),
	} {
		check(path, "", 200, page(bad), 503)
	}
	check("queue?section=suggestions&singletons=1", "", 200, strings.Replace(page(weak), "review", "suggestions", 1), 503)
}

// Exercise the authenticated mobile handler and HTTP client together. The
// gallery fixture requires byte-for-byte replay, including the accepted proof.
func TestGalleryWeakReviewQuickReplay(t *testing.T) {
	check := newAlbumQueueCheck(t)
	rev, guard := strings.Repeat("a", 64), strings.Repeat("c", 64)
	for _, person := range []string{strings.Repeat("b", 64), strings.Repeat("d", 64)} {
		source, target, request := uuid.NewString(), uuid.NewString(), uuid.NewString()
		page := fmt.Sprintf(`{"section":"review","albums":[{"id":"%s","revision":"%s","title":"Group","label":"","count":2,"unconfirmed":2,"review_state":"weak","similarity":0.41,"suggestion":{"person_id":"%s","matched_photos":2,"reference_photos":1,"confidence":"weak","suggestion_revision":"%s"}}]}`, source, rev, person, guard)
		check("queue?person_id="+person+"&section=review&singletons=1", "", 200, page, 200)
		intent := fmt.Sprintf(`{"request_id":"%s","albums":[{"id":"%s","revision":"%s"}],"person_id":"%s","destination":{"id":"%s","revision":"%s"},"suggestion_revision":"%s"}`, request, source, rev, person, target, rev, guard)
		result := fmt.Sprintf(`{"album_id":"%s","count":3,"confirmed":3}`, target)
		check("quick-assign", intent, 503, "lost", 503)
		check("quick-assign", intent, 200, result, 200)
		check("quick-assign", intent, 200, result, 200)
		check("quick-assign", strings.Replace(intent, guard, rev, 1), 409, "conflict", 409)
		check("assign", intent, 0, "", 400)
	}
}

func TestGalleryAlbumQueueActionable(t *testing.T) {
	check := newAlbumQueueCheck(t)
	const path = "queue?section=review&singletons=1"
	rev, alias := strings.Repeat("a", 64), strings.Repeat("b", 64)
	group := fmt.Sprintf(`{"album_id":"%s","person_id":"%s","revision":"%s","faces":5}`, uuid.NewString(), alias, rev)
	page := func(counts string) string {
		return `{"section":"review","albums":[],"preparation":{"ready":0,"total":88,"actionable":{"revision":"` + rev + `",` + counts + `}}}`
	}
	valid := `"groups":1,"faces":5,"photos":4,"ranked_groups":0,"named":[` + group + `]`
	// A person's unfinished groups stay actionable throughout rescoring.
	// Never pass another person's group through the scoped queue.
	personal := "queue?person_id=" + alias + "&section=review&singletons=1"
	for _, ready := range []int{0, 3, 88} {
		reply := strings.Replace(page(valid), `"ready":0`, fmt.Sprintf(`"ready":%d`, ready), 1)
		check(path, "", 200, reply, 200)
		check(personal, "", 200, reply, 200)
		check(personal, "", 200, strings.Replace(reply, alias, strings.Repeat("c", 64), 1), 503)
	}
	check(path, "", 200, page(`"groups":0,"faces":0,"photos":0,"ranked_groups":0,"named":[]`), 200)
	check(path, "", 200, page(`"groups":2,"faces":7,"photos":6,"ranked_groups":1,"named":[`+group+`]`), 200)
	for _, bad := range []string{
		strings.Replace(valid, alias, "bad", 1), strings.Replace(valid, rev, "bad", 1),
		strings.Replace(valid, `"groups":1`, `"groups":0`, 1),
		strings.Replace(valid, `"photos":4`, `"photos":6`, 1),
		strings.Replace(valid, `"faces":5`, `"faces":6`, 1),
		strings.Replace(valid, `"ranked_groups":0,`, "", 1),
		`"groups":0,"faces":0,"photos":0,"ranked_groups":0,"named":null`,
		`"groups":2,"faces":10,"photos":4,"ranked_groups":0,"named":[` + group + `,` + group + `]`,
	} {
		check(path, "", 200, page(bad), 503)
	}
}
