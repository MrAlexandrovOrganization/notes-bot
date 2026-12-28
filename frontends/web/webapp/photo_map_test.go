package webapp

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"notes-bot/internal/diaryreview"
	"notes-bot/internal/galleryreview"
	loc "notes-bot/proto/location/v1"
)

type syntheticArchive struct {
	requests, previews atomic.Int32
	historical         atomic.Bool
	edit, legacy       atomic.Bool
}

func mapFixture(t *testing.T) (*App, *syntheticArchive) {
	a := testApp(t)
	a.Cfg.RootID = 101
	history := newTestReviewStore()
	history.daily["01-May-2025"] = map[string]diaryreview.Action{"places": {Op: "answer", Value: `["Другая зона"]`}}
	a.Review = history
	const city = "11111111-1111-4111-8111-111111111111"
	const cafe = "22222222-2222-4222-8222-222222222222"
	const person = "33333333-3333-4333-8333-333333333333"
	a.GeoReminders = &webGeoRemindersClient{places: []*loc.Place{
		{Id: city, Name: "Портовый", Latitude: 12.29, Longitude: -42.34, RadiusM: 3200},
		{Id: "44444444-4444-4444-8444-444444444444", Name: "Скрытое место", Latitude: 12.34, Longitude: -42.34, RadiusM: 100},
		{Id: cafe, Name: "Кафе у воды", Latitude: 12.25, Longitude: -42.25, RadiusM: 180},
	}}
	stats := &syntheticArchive{}
	token := strings.Repeat("X", 40)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.Method != "GET" && r.URL.Path != "/api/notes/search") || r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("Cookie") != "" {
			t.Error("wrong private request")
			w.WriteHeader(403)
			return
		}
		switch {
		case r.URL.Path == "/api/notes/cards":
			if r.URL.Query().Get("limit") != "1" || r.URL.Query().Get("kind") != "places" {
				t.Error("wrong cards scope")
			}
			_, _ = w.Write([]byte(`{"cards":[],"suggestions":["кафе у воды","Кафе у воды","Лишнее"]}`))
		case r.URL.Path == "/api/notes/archive" || r.URL.Path == "/api/notes/search":
			stats.requests.Add(1)
			empty := galleryreview.Assignment{State: "empty", Revision: strings.Repeat("b", 64), Values: []string{}, IDs: []string{}}
			page := galleryreview.ArchivePage{Photos: []galleryreview.Photo{}}
			start, stop := 0, 6
			search := r.URL.Path == "/api/notes/search"
			if search {
				var q galleryreview.SearchRequest
				if r.Method != "POST" || r.URL.RawQuery != "" || json.NewDecoder(r.Body).Decode(&q) != nil || q.Query != "#кафе у воды" || q.Limit != 60 || q.SimilarID != "" {
					t.Error("unexpected tag search")
				}
				stop = 3
			} else {
				if r.URL.Query().Get("cursor") != "" || r.URL.Query().Get("limit") != "100" {
					t.Error("archive traversal")
				}
				page.NextCursor = "next"
				if stats.historical.Load() {
					start = 3
				}
			}
			for i := start; i < stop; i++ {
				stamp := time.Date(2025, 5, 1-i, 12, 30, 0, 0, time.UTC)
				photo := galleryreview.Photo{ID: strings.Repeat(string("abcdef"[i]), 64), TakenAt: &stamp, DateSource: "metadata", Tags: []string{}, People: empty, Places: empty}
				switch i {
				case 0:
					if !stats.edit.Load() {
						photo.Places.State = "selected"
						photo.Places.IDs = []string{city, cafe}
						photo.Places.Values = []string{"Портовый", "Кафе у воды"}
					}
					photo.People.State = "selected"
					photo.People.Values = []string{"Анна"}
					photo.People.IDs = []string{person}
				case 1:
					photo.Places.State = "selected"
					photo.Places.IDs = []string{cafe}
					photo.Places.Values = []string{"Кафе у воды"}
				case 2:
					photo.Places.State = "selected"
					photo.Places.IDs = []string{""}
					photo.Places.Values = []string{"Портовый"}
				case 3:
					photo.Places.State = "unknown"
				case 4:
					photo.Places.State = "inapplicable"
				}
				page.Photos = append(page.Photos, photo)
			}
			if search {
				_ = json.NewEncoder(w).Encode(map[string]any{"photos": page.Photos, "semantic_available": true})
			} else {
				_ = json.NewEncoder(w).Encode(page)
			}
		case r.URL.Path == "/api/notes/photo-map/exif":
			if stats.legacy.Load() {
				w.WriteHeader(404)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"checked": 2, "points": []any{map[string]any{"id": strings.Repeat("a", 64), "latitude": 12.31, "longitude": -42.23, "accuracy_m": 7}}})
		case strings.HasSuffix(r.URL.Path, "/preview") && r.URL.Query().Get("size") == "small":
			stats.previews.Add(1)
			img := image.NewRGBA(image.Rect(0, 0, 180, 120))
			seed := int(strings.TrimPrefix(r.URL.Path, "/api/notes/photos/")[0] - 'a')
			for y := 0; y < 120; y++ {
				for x := 0; x < 180; x++ {
					pixel := color.RGBA{uint8(176 + seed*12), 214, 223, 255}
					if (x-42-seed*17)*(x-42-seed*17)+(y-36)*(y-36) < 400 {
						pixel = color.RGBA{255, 201, 110, 255}
					}
					if y > 54+(x+seed*27)%133/3 {
						pixel = color.RGBA{94, 149, 137, 255}
					}
					if y > 90-x/7 {
						pixel = color.RGBA{uint8(28 + seed*9), 103, 110, 255}
					}
					img.SetRGBA(x, y, pixel)
				}
			}
			_ = jpeg.Encode(w, img, nil)
		default:
			t.Error("unexpected request")
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(server.Close)
	client, err := galleryreview.New(strings.TrimPrefix(server.URL, "http://"), "photos.test", token)
	require.NoError(t, err)
	a.Gallery = client
	return a, stats
}

func TestPrivatePhotoMap(t *testing.T) {
	a, stats := mapFixture(t)
	snap, err := a.buildPhotoMap(t.Context(), 0)
	require.NoError(t, err)
	a.photoMap.current.Store(snap)
	require.EqualValues(t, 2, stats.requests.Load())
	require.Zero(t, stats.previews.Load())
	router := a.NewMobileRouter()
	call := func(path, body string, c *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, "https://notes.test"+photoMapPath+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		require.Equal(t, status, w.Code)
		require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
		return w
	}
	require.NotContains(t, call("", "", nil, 200).Body.String(), "Портовый")
	for _, path := range []string{"/data", "/day?date=01-May-2025", "/thumb?id=" + strings.Repeat("a", 64), "/view.js"} {
		call(path, "", nil, 401)
		call(path, "", &http.Cookie{Name: mapCookie, Value: a.signSession(mobileSessionPrefix+"device", time.Now().Add(time.Hour))}, 401)
	}
	call("/login", "password=wrong", nil, 401)
	cookie := call("/login", "password="+a.Cfg.WebPassword, nil, 303).Result().Cookies()[0]
	require.True(t, cookie.Secure && cookie.HttpOnly)
	webReq := httptest.NewRequest("GET", "https://notes.test/day", nil)
	webReq.AddCookie(&http.Cookie{Name: sessionCookieName, Value: cookie.Value})
	_, valid := a.webSession(webReq)
	require.False(t, valid)
	call("", "", cookie, 200)
	cross := httptest.NewRequest("GET", "https://notes.test"+photoMapPath+"/data", nil)
	cross.AddCookie(cookie)
	cross.Header.Set("Origin", "https://example.invalid")
	blocked := httptest.NewRecorder()
	router.ServeHTTP(blocked, cross)
	require.Equal(t, 403, blocked.Code)
	cross.URL.Path = photoMapPath
	cross.Header.Set("Sec-Fetch-Mode", "navigate")
	cross.Header.Set("Sec-Fetch-Site", "cross-site")
	login := httptest.NewRecorder()
	router.ServeHTTP(login, cross)
	require.Equal(t, 200, login.Code)
	require.Equal(t, mapLogin, login.Body.String())
	head := httptest.NewRequest("HEAD", "https://notes.test"+photoMapPath+"/data", nil)
	head.AddCookie(cookie)
	header := httptest.NewRecorder()
	router.ServeHTTP(header, head)
	require.Equal(t, 200, header.Code)
	require.Equal(t, snap.updated, header.Header().Get("X-Map-Version"))
	require.Empty(t, header.Body.String())
	var data mapData
	require.NoError(t, json.Unmarshal(call("/data", "", cookie, 200).Body.Bytes(), &data))
	require.Len(t, data.Photos, 6)
	require.Len(t, data.Zones, 2)
	require.NotContains(t, string(snap.data), "Скрытое место")
	require.Len(t, data.Photos[0].Places, 2)
	require.Len(t, data.Photos[0].People, 1)
	require.NotNil(t, data.Photos[0].EXIF)
	require.Nil(t, data.Photos[1].EXIF)
	require.Empty(t, data.Photos[2].Places[0].ID)
	require.NotContains(t, string(snap.data), "Другая зона")
	require.JSONEq(t, `["Другая зона"]`, call("/day?date=01-May-2025", "", cookie, 200).Body.String())
	call("/thumb?id=not-found", "", cookie, 404)
	preview := call("/thumb?id="+data.Photos[0].ID, "", cookie, 200)
	_, err = jpeg.Decode(bytes.NewReader(preview.Body.Bytes()))
	require.NoError(t, err)
	require.EqualValues(t, 1, stats.previews.Load())
	require.EqualValues(t, 2, stats.requests.Load())
	stats.edit.Store(true)
	stats.legacy.Store(true)
	next, err := a.buildPhotoMap(t.Context(), 0)
	require.NoError(t, err)
	var after mapData
	require.NoError(t, json.Unmarshal(next.data, &after))
	require.Empty(t, after.Photos[0].Places)
	require.Len(t, after.Zones, 1)
	require.Nil(t, after.Checked)
	require.Nil(t, after.Photos[0].EXIF)
	call("/logout", "exit=1", cookie, 303)
	call("/data", "", cookie, 401)
}

func TestPhotoMapHistoricalTags(t *testing.T) {
	a, stats := mapFixture(t)
	stats.historical.Store(true)
	snapshot, err := a.buildPhotoMap(t.Context(), 0)
	require.NoError(t, err)
	require.Len(t, snapshot.ids, 5)
	require.True(t, snapshot.ids[strings.Repeat("a", 64)])
	require.False(t, snapshot.ids[strings.Repeat("c", 64)])
	require.EqualValues(t, 2, stats.requests.Load())
	tags := strings.Fields("a b c d e f g h i j")
	active := map[string]bool{}
	for _, tag := range tags {
		active[tag] = true
	}
	require.Equal(t, tags[:8], mapTags(active, tags))
}
