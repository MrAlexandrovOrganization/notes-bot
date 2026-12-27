package webapp

import (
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

func timelinePage(t *testing.T, id, section string, offset int) galleryreview.AlbumPage {
	t.Helper()
	var p galleryreview.AlbumPage
	require.NoError(t, json.Unmarshal([]byte(`{"people":[],"faces":[],"photos":[]}`), &p))
	p.Album = galleryreview.Album{ID: id, Revision: strings.Repeat("a", 64), Title: "Альбом", Count: 15, Unconfirmed: 2}
	p.Order, p.Section, p.TimelineRevision, p.Offset = "timeline", section, strings.Repeat("b", 64), offset
	var positions []int
	for i := range 15 {
		pending := i == 11 || i == 14
		if section == "all" || (section == "pending") == pending {
			positions = append(positions, i)
		}
	}
	p.More = offset+12 < len(positions)
	for _, i := range positions[min(offset, len(positions)):min(offset+12, len(positions))] {
		photoID, key := fmt.Sprintf("%064x", i+1), fmt.Sprintf("%064x", i+101)
		cover := galleryreview.Cover{PhotoID: photoID, Box: []float64{0.1, 0.2, 0.3, 0.4}}
		if p.Album.Cover == nil {
			p.Album.Cover = &cover
		}
		face := galleryreview.Face{Cover: cover, ID: key, GroupID: id, Status: "pending", Ref: galleryreview.FaceRef{
			PhotoID: photoID, Key: key, AlbumID: id, Proof: strings.Repeat("f", 64),
		}}
		if i != 11 && i != 14 {
			face.Status, face.Label, face.Ref.Revision = "confirmed", "Анна", uuid.NewString()
		}
		field := galleryreview.Assignment{Revision: strings.Repeat("c", 64), Values: []string{}, IDs: []string{}}
		photo := galleryreview.Photo{ID: photoID, Tags: []string{}, People: field, Places: field}
		if i != 14 {
			day := 20 - i
			// Same instant as the pending crop at offset 11.
			if i == 12 {
				day = 9
			}
			at := time.Date(2026, time.January, day, 12, 30, 0, 123456789, time.UTC)
			photo.TakenAt, photo.DateSource = &at, "metadata"
			if i == 13 {
				photo.DateSource = "filename"
			}
		}
		p.Faces = append(p.Faces, face)
		p.Photos = append(p.Photos, photo)
	}
	return p
}

func TestGalleryTimelineMobile(t *testing.T) {
	id := uuid.NewString()
	path := "/mobile/v1/review/gallery/albums/" + id
	type step struct {
		query  string
		reply  []byte
		status int
	}
	steps := make(chan step, 1)
	router, token := coverageRouter(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case e := <-steps:
			if r.Method != "GET" || r.RequestURI != "/api/notes/albums/"+id+"?"+e.query {
				t.Errorf("unexpected request %s", r.RequestURI)
			}
			w.WriteHeader(e.status)
			_, _ = w.Write(e.reply)
		default:
			t.Error("unexpected request to Gallery")
			w.WriteHeader(500)
		}
	})
	require.Equal(t, 401, mobileRequest(router, "GET", path+"?order=timeline", "", "").Code)
	require.Equal(t, 400, mobileRequest(router, "GET", "/mobile/v1/review/gallery/albums?order=timeline", token, "").Code)
	for _, q := range []string{"order=", "order=other", "order=timeline&order=timeline", "section=all", "revision=" + strings.Repeat("a", 64),
		"timeline_revision=" + strings.Repeat("b", 64), "order=timeline&pending=false", "order=timeline&pending=true",
		"order=timeline&section=other", "order=timeline&section=", "order=timeline&revision=", "order=timeline&timeline_revision=",
		"order=timeline&revision=" + strings.Repeat("A", 64), "order=timeline&timeline_revision=00", "order=timeline&offset=-1"} {
		require.Equal(t, 400, mobileRequest(router, "GET", path+"?"+q, token, "").Code, q)
	}
	check := func(input, query string, p galleryreview.AlbumPage, upstream, want int) {
		t.Helper()
		data, err := json.Marshal(p)
		require.NoError(t, err)
		steps <- step{query, data, upstream}
		res := mobileRequest(router, "GET", path+"?"+input, token, "")
		require.Empty(t, steps)
		require.Equal(t, want, res.Code, input)
		require.Equal(t, "no-store", res.Header().Get("Cache-Control"))
		if want == 200 {
			require.JSONEq(t, string(data), res.Body.String())
		}
	}
	first := timelinePage(t, id, "all", 0)
	check("order=timeline", "offset=0&order=timeline&section=all", first, 200, 200)
	require.Equal(t, "pending", first.Faces[11].Status)
	second := timelinePage(t, id, "all", 12)
	require.Equal(t, "confirmed", second.Faces[0].Status)
	require.True(t, first.Photos[11].TakenAt.Equal(*second.Photos[0].TakenAt))
	require.Less(t, first.Photos[11].ID, second.Photos[0].ID)
	for _, section := range []string{"pending", "confirmed"} {
		p := timelinePage(t, id, section, 0)
		p.Faces[0].Status, p.Faces[0].Label, p.Faces[0].Ref.Revision = "pending", "", ""
		if section == "pending" {
			p.Faces[0].Status, p.Faces[0].Label, p.Faces[0].Ref.Revision = "confirmed", "Example", uuid.NewString()
		}
		q := "offset=0&order=timeline&section=" + section
		check(q, q, p, 200, 503)
	}
	for _, section := range []string{"confirmed", "pending", "all"} {
		for _, offset := range []int{0, 12, 15} {
			q := fmt.Sprintf("offset=%d&order=timeline&section=%s", offset, section)
			check(q, q, timelinePage(t, id, section, offset), 200, 200)
		}
	}
	page := timelinePage(t, id, "all", 12)
	query := "offset=12&order=timeline&revision=" + page.Album.Revision + "&section=all&timeline_revision=" + page.TimelineRevision
	check(query, query, page, 200, 200)
	check(query, query, page, 409, 409)
	check(query, query, page, 404, 404)
	for _, revision := range []string{page.Album.Revision, page.TimelineRevision} {
		q := strings.Replace(query, revision, strings.Repeat("c", 64), 1)
		check(q, q, page, 200, 409)
	}
	for _, mutate := range []func(*galleryreview.AlbumPage){
		func(p *galleryreview.AlbumPage) { p.Order = "" },
		func(p *galleryreview.AlbumPage) { p.Section = "pending" },
		func(p *galleryreview.AlbumPage) { p.TimelineRevision = "" },
		func(p *galleryreview.AlbumPage) { p.Album.Revision = "" },
		func(p *galleryreview.AlbumPage) { p.Album.Unconfirmed = 0 },
		func(p *galleryreview.AlbumPage) { p.Album.Unconfirmed = 14 },
		func(p *galleryreview.AlbumPage) {
			p.Photos[1].TakenAt = p.Photos[2].TakenAt
			p.Photos[1].DateSource = ""
			p.Photos[2].TakenAt = p.Photos[0].TakenAt
			p.Photos[2].DateSource = "metadata"
		},
		func(p *galleryreview.AlbumPage) {
			p.Photos[0].TakenAt, p.Photos[1].TakenAt = p.Photos[1].TakenAt, p.Photos[0].TakenAt
		},
		func(p *galleryreview.AlbumPage) { p.More = true },
		func(p *galleryreview.AlbumPage) { p.Faces = p.Faces[:2]; p.Photos = p.Photos[:2] },
		func(p *galleryreview.AlbumPage) { p.Faces[2] = p.Faces[1]; p.Photos[2] = p.Photos[1] },
		func(p *galleryreview.AlbumPage) {
			p.Photos[2].ID = p.Photos[1].ID
			p.Faces[2].PhotoID = p.Photos[1].ID
			p.Faces[2].Ref.PhotoID = p.Photos[1].ID
		},
		func(p *galleryreview.AlbumPage) { p.Photos[1].DateSource = "gps" },
		func(p *galleryreview.AlbumPage) { p.Photos[1].DateSource = "" },
		func(p *galleryreview.AlbumPage) { p.Photos[2].DateSource = "metadata" },
		func(p *galleryreview.AlbumPage) { p.Album.Cover = nil },
	} {
		p := timelinePage(t, id, "all", 12)
		mutate(&p)
		check(query, query, p, 200, 503)
	}
}

func TestGalleryTimelineDirectoryRefresh(t *testing.T) {
	id := uuid.NewString()
	page := timelinePage(t, id, "pending", 0)
	q := "?offset=0&order=timeline&revision=" + page.Album.Revision + "&section=pending&timeline_revision=" + page.TimelineRevision
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n%3 == 2 {
			if r.Method != "POST" || r.URL.Path != "/api/notes/people/directory" {
				t.Error("expected directory refill")
			}
			_, _ = io.WriteString(w, `{"stored":true}`)
			return
		}
		if r.RequestURI != "/api/notes/albums/"+id+q {
			t.Error("lost timeline parameters")
		}
		if n == 6 {
			w.WriteHeader(409)
			return
		}
		p := page
		ready := n == 3
		p.DirectoryAvailable = &ready
		_ = json.NewEncoder(w).Encode(p)
	}))
	defer server.Close()
	a := testApp(t)
	a.Core = directoryCore{}
	a.Review = directoryStore{directory: diaryreview.People{Names: []string{"Анна"}, IDs: map[string]string{"Анна": uuid.NewString()}}}
	var err error
	a.Gallery, err = galleryreview.New(strings.TrimPrefix(server.URL, "http://"), "gallery.test", strings.Repeat("x", 48))
	require.NoError(t, err)
	router := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	get := func() *httptest.ResponseRecorder {
		return mobileRequest(router, "GET", "/mobile/v1/review/gallery/albums/"+id+q, token, "")
	}
	first := get()
	require.Equal(t, 200, first.Code)
	require.Contains(t, first.Body.String(), `"directory_available":true`)
	require.Equal(t, 409, get().Code)
	require.EqualValues(t, 6, calls.Load())
}
