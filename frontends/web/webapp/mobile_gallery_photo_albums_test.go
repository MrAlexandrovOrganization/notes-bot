package webapp

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGalleryPhotoAlbumsMobile(t *testing.T) {
	const base = "/mobile/v1/review/gallery/people/photo-albums"
	const path = "/api/notes/people/photo-albums"
	const id = "11111111-1111-4111-8111-111111111111"
	const other = "22222222-2222-4222-8222-222222222222"
	rev, alias, pic, pic2 := strings.Repeat("d", 64), strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	cover := fmt.Sprintf(`{"photo_id":"%s"}`, pic)
	face := fmt.Sprintf(`{"photo_id":"%s","box":[0,0,0.3,0.5]}`, pic2)
	album := fmt.Sprintf(`{"id":"%s","person_id":"%s","label":"Alex","count":1,"face_count":0,"face_album_ids":[],"cover":%s,"revision":"%s"}`, id, alias, cover, rev)
	photo := fmt.Sprintf(`{"id":"%s","tags":["Alex"],"people":{"state":"selected","revision":"%s","values":["Alex"],"ids":["%s"]},"places":{"state":"empty","revision":"%s","values":[],"ids":[]}}`, pic, rev, id, rev)
	detail := fmt.Sprintf(`{"album":%s,"photos":[%s],"faces":[],"offset":0,"more":false,"revision":"%s"}`, album, photo, rev)
	mixed := strings.NewReplacer(cover, face, `"count":1`, `"count":2`, `"face_count":0`, `"face_count":1`, `"face_album_ids":[]`, `"face_album_ids":["`+other+`"]`).Replace(album)
	both := strings.NewReplacer(album, mixed, photo, photo+","+strings.ReplaceAll(photo, pic, pic2), `"faces":[]`, `"faces":[`+face+`]`).Replace(detail)
	index := fmt.Sprintf(`{"albums":[%s,%s],"offset":0,"more":false,"revision":"%s"}`, album, strings.NewReplacer(id, other, alias, rev).Replace(album), pic2)
	type reply struct {
		uri, body string
		status    int
	}
	replies := make(chan reply, 1)
	router, token := coverageRouter(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case v := <-replies:
			if r.Method != "GET" || r.URL.RequestURI() != path+v.uri {
				t.Errorf("unexpected upstream %s %s", r.Method, r.URL.RequestURI())
			}
			w.WriteHeader(v.status)
			_, _ = w.Write([]byte(v.body))
		default:
			t.Error("unexpected upstream call")
		}
	})
	require.Equal(t, 401, mobileRequest(router, "GET", base, "", "").Code)
	for _, suffix := range []string{"/" + alias, "/bad", "?limit=0", "?limit=61", "?offset=1", "?offset=-1", "?offset=0&offset=0", "?revision=", "?revision=bad", "?other=1", "?limit=1;extra=1"} {
		require.Equal(t, 400, mobileRequest(router, "GET", base+suffix, token, "").Code, suffix)
	}
	check := func(suffix, uri, body string, status, want int) {
		t.Helper()
		replies <- reply{uri, body, status}
		res := mobileRequest(router, "GET", base+suffix, token, "")
		require.Empty(t, replies)
		require.Equal(t, want, res.Code)
		if want == 200 {
			require.JSONEq(t, body, res.Body.String())
		}
	}
	check("", "?limit=60&offset=0", index, 200, 200)
	check("", "?limit=60&offset=0", strings.ReplaceAll(index, other, id), 200, 503)
	const endpoint = "/" + id
	require.True(t, PrivateDiagnosticRoute(httptest.NewRequest("GET", base+endpoint+"?revision="+rev, nil)))
	const upstream = endpoint + "?limit=12&offset=0"
	check(endpoint, upstream, detail, 200, 200)
	check(endpoint, upstream, both, 200, 200)
	withTopics := func(fields string) string { return strings.Replace(detail, `"people":`, fields+`,"people":`, 1) }
	check(endpoint, upstream, withTopics(`"topic_tags":[],"tag_revision":"`+rev+`"`), 200, 200)
	for _, bad := range []string{
		`"topic_tags":[]`, `"tag_revision":"` + rev + `"`,
		`"topic_tags":[],"tag_revision":"bad"`,
		`"topic_tags":["А","а"],"tag_revision":"` + rev + `"`,
	} {
		check(endpoint, upstream, withTopics(bad), 200, 503)
	}
	withEvidence := func(raw, evidence string) string {
		return strings.Replace(raw, `"people":{`, `"people":{`+evidence+",", 1)
	}
	noFaces := withEvidence(photo, `"has_confirmed_faces":false,"confirmed_ids":[]`)
	check(endpoint, upstream, strings.Replace(detail, photo, noFaces, 1), 200, 200)
	linked := withEvidence(strings.ReplaceAll(photo, pic, pic2), `"has_confirmed_faces":true,"confirmed_ids":["`+id+`","`+other+`"]`)
	check(endpoint, upstream, strings.Replace(both, photo+","+strings.ReplaceAll(photo, pic, pic2), noFaces+","+linked, 1), 200, 200)
	check(endpoint, upstream, withEvidence(detail, `"has_confirmed_faces":true,"confirmed_ids":[]`), 200, 200)
	for _, bad := range []string{
		`"confirmed_ids":[]`, `"has_confirmed_faces":false`,
		`"has_confirmed_faces":true,"confirmed_ids":null`,
		`"has_confirmed_faces":false,"confirmed_ids":["` + id + `"]`,
		`"has_confirmed_faces":true,"confirmed_ids":["bad"]`,
		`"has_confirmed_faces":true,"confirmed_ids":["` + id + `","` + id + `"]`,
	} {
		check(endpoint, upstream, withEvidence(detail, bad), 200, 503)
	}
	// A manual mark and a face may refer to the same photo.
	withManual := func(body, ids string) string { return `{"manual_photo_ids":` + ids + "," + body[1:] }
	check(endpoint, upstream, withManual(detail, `["`+pic+`"]`), 200, 200)
	check(endpoint, upstream, withManual(both, `["`+pic+`","`+pic2+`"]`), 200, 200)
	for _, ids := range []string{`["` + pic2 + `"]`, `["` + pic + `","` + pic + `"]`, `["bad"]`} {
		check(endpoint, upstream, withManual(detail, ids), 200, 503)
	}
	last := strings.NewReplacer(photo+",", "", `"offset":0`, `"offset":1`).Replace(both)
	check(endpoint+"?offset=1&limit=1&revision="+rev, endpoint+"?limit=1&offset=1&revision="+rev, last, 200, 200)
	check(endpoint+"?offset=1&limit=1&revision="+rev, endpoint+"?limit=1&offset=1&revision="+rev, withManual(last, "[]"), 200, 200)
	check(endpoint+"?offset=1&limit=1&revision="+rev, endpoint+"?limit=1&offset=1&revision="+rev, withManual(last, `["`+pic+`"]`), 200, 503)
	for _, bad := range []string{strings.Replace(detail, id, other, 1), strings.Replace(detail, cover, face, 1), strings.Replace(both, face+"]", face+","+face+"]", 1), strings.ReplaceAll(both, photo, strings.ReplaceAll(photo, pic, pic2)), strings.Replace(both, face+"]", strings.ReplaceAll(face, pic2, alias)+"]", 1), strings.Replace(detail, rev, pic2, 1)} {
		check(endpoint, upstream, bad, 200, 503)
	}
	for _, code := range []int{404, 409, 503} {
		check(endpoint, upstream, "", code, code)
	}
}
