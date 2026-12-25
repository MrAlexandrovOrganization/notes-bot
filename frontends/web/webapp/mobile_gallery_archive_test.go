package webapp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"notes-bot/frontends/telegram/clients"
	"notes-bot/internal/diarytext"
	"notes-bot/internal/galleryreview"
	loc "notes-bot/proto/location/v1"
)

type archiveHistory struct{ testReviewStore }

func (archiveHistory) PlaceHistory(context.Context, string) ([]diarytext.PlaceStat, error) {
	return []diarytext.PlaceStat{{Label: "парк"}, {Label: "Кино", Visits: 3}}, nil
}

func TestGalleryArchiveMobile(t *testing.T) {
	a := testApp(t)
	core := newFakeCore()
	core.dirs["Tags/People"] = []clients.DirEntry{{Name: "Марта.md"}}
	a.Core = core
	a.Review = archiveHistory{newTestReviewStore()}
	placeID := uuid.NewString()
	geo := &webGeoRemindersClient{places: []*loc.Place{{Id: placeID, Name: "Парк", Latitude: 12.34, Longitude: 56.78}}}
	a.GeoReminders = geo
	id, revision := strings.Repeat("a", 64), strings.Repeat("b", 64)
	empty := galleryreview.Assignment{Revision: revision, Values: []string{}, IDs: []string{}}
	photo := galleryreview.Photo{ID: id, Tags: []string{"Фото #1"}, People: empty, Places: galleryreview.Assignment{Revision: revision, Values: []string{"Парк"}, IDs: []string{placeID}}}
	secret := strings.Repeat("X", 48)
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "photos.test" || r.Header.Get("Authorization") != "Bearer "+secret || r.Header.Get("Cookie") != "" {
			t.Error("wrong credentials")
			http.Error(w, "denied", 403)
			return
		}
		q := r.URL.Query()
		switch r.URL.Path {
		case "/api/notes/archive":
			if len(q) != 4 || q.Get("limit") != "36" || q.Get("period") != "2025-12" || q.Get("tag") != "Фото #1" {
				t.Error("filters or routing")
			}
			switch q.Get("cursor") {
			case "":
				_ = json.NewEncoder(w).Encode(galleryreview.ArchivePage{Photos: []galleryreview.Photo{photo}, NextCursor: "next_-1"})
			case "next_-1":
				_ = json.NewEncoder(w).Encode(galleryreview.ArchivePage{Photos: []galleryreview.Photo{}})
			case "repeat":
				_ = json.NewEncoder(w).Encode(galleryreview.ArchivePage{Photos: []galleryreview.Photo{photo}, NextCursor: "repeat"})
			default:
				t.Error("bad cursor")
			}
		case "/api/notes/photos/" + id + "/archive":
			_ = json.NewEncoder(w).Encode(photo)
		case "/api/notes/action":
			var payload map[string]any
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&payload) != nil || payload["op"] != "edit" {
				t.Error("edit not forwarded")
			}
			ids, ok := payload["ids"].([]any)
			if !ok || (payload["value"] == "[]" && len(ids) != 0) || (payload["value"] == `["Парк"]` && (len(ids) != 1 || ids[0] != placeID)) {
				t.Error("canonical IDs lost")
			}
			_, _ = w.Write([]byte(`{"stored":true}`))
		default:
			t.Error("unexpected request")
			http.NotFound(w, r)
		}
	}))
	defer service.Close()
	var err error
	a.Gallery, err = galleryreview.New(strings.TrimPrefix(service.URL, "http://"), "photos.test", secret)
	require.NoError(t, err)
	router := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	const path = "/mobile/v1/review/gallery/"
	get := func(q string, status int) string {
		t.Helper()
		res := mobileRequest(router, "GET", path+q, token, "")
		require.Equal(t, status, res.Code)
		require.Contains(t, res.Header().Get("Cache-Control"), "no-store")
		require.NotContains(t, res.Body.String(), secret)
		return res.Body.String()
	}
	require.JSONEq(t, `{"people":[{"name":"Марта","id":""}],"places":[{"id":"`+placeID+`","name":"Парк"},{"id":"","name":"Кино"}]}`, get("directory", 200))
	require.Equal(t, a.Cfg.RootID, geo.listOwner)
	query := "archive?period=2025-12&tag=" + url.QueryEscape("Фото #1") + "&unused=secret"
	var page galleryreview.ArchivePage
	require.NoError(t, json.Unmarshal([]byte(get(query, 200)), &page))
	require.Equal(t, []galleryreview.Photo{photo}, page.Photos)
	require.Equal(t, "next_-1", page.NextCursor)
	require.JSONEq(t, `{"photos":[],"next_cursor":""}`, get(query+"&cursor="+page.NextCursor, 200))
	get(query+"&cursor=repeat", 503)
	b, err := json.Marshal(photo)
	require.NoError(t, err)
	require.JSONEq(t, string(b), get("archive?id="+id, 200))
	for _, q := range []string{"limit=0", "limit=101", "limit=abc", "cursor=../", "id=..", "id=" + id + "&tag=x"} {
		get("archive?"+q, 400)
	}
	post := func(value string, ids []string, code int) {
		t.Helper()
		data, err := json.Marshal(galleryreview.Action{ID: id, Kind: "places", Key: uuid.NewString(), Revision: revision, Op: "edit", Value: value, IDs: ids})
		require.NoError(t, err)
		require.Equal(t, code, mobileRequest(router, "POST", path+"action", token, string(data)).Code)
	}
	post(`["Парк"]`, []string{placeID}, 200)
	post("[]", []string{}, 200)
	post("[]", nil, 400)
	post(`["Парк"]`, []string{}, 400)
	post(`["Парк"]`, []string{"bad"}, 400)
	post(`["Парк","Кино"]`, []string{placeID, placeID}, 400)
}
