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
	"notes-bot/internal/diaryreview"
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
	placeID, personID := uuid.NewString(), uuid.NewString()
	geo := &webGeoRemindersClient{places: []*loc.Place{{Id: placeID, Name: "Парк", Latitude: 12.34, Longitude: 56.78}}}
	a.GeoReminders = geo
	id, revision := strings.Repeat("a", 64), strings.Repeat("b", 64)
	noFaces := false
	nobody := galleryreview.Assignment{Revision: revision, State: "none", Values: []string{}, IDs: []string{},
		HasConfirmedFaces: &noFaces, ConfirmedIDs: &[]string{}}
	photo := galleryreview.Photo{ID: id, TopicTags: &[]string{"Тема"}, TagRevision: strings.Repeat("c", 64),
		Tags: []string{"Фото #1"}, People: nobody, Places: galleryreview.Assignment{Revision: revision, State: "selected", Values: []string{"Парк"}, IDs: []string{placeID}}}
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
			if payload["value"] == `["Женя"]` && (payload["kind"] != "people" || len(ids) != 1 || ids[0] != personID) {
				t.Error("selected person's UUID changed")
			}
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
	selection, err := json.Marshal(galleryreview.Action{
		ID: id, Kind: "people", Key: uuid.NewString(), Revision: revision, Op: "edit", Value: `["Женя"]`, IDs: []string{personID},
	})
	require.NoError(t, err)
	require.Equal(t, 200, mobileRequest(router, "POST", path+"action", token, string(selection)).Code)
	post(`["Парк"]`, []string{placeID}, 200)
	post("[]", []string{}, 200)
	post("[]", nil, 400)
	for _, invalid := range []string{"later", "empty", "selected", "NONE", " none", `"none"`, "null"} {
		post(invalid, []string{}, 400)
	}
	post(`["Парк"]`, []string{}, 400)
	post(`["Парк"]`, []string{"bad"}, 400)
	post(`["Парк","Кино"]`, []string{placeID, placeID}, 400)
}

func TestGalleryExplicitAnswersMobile(t *testing.T) {
	// This store fails on any attempt to enqueue a person or create a card.
	a := testApp(t)
	a.Review = &progressMarksStore{testReviewStore: newTestReviewStore()}
	sent := make(chan galleryreview.Action, 1)
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got galleryreview.Action
		if r.Method != "POST" || r.URL.Path != "/api/notes/action" || json.NewDecoder(r.Body).Decode(&got) != nil {
			t.Error("unexpected Gallery request")
			w.WriteHeader(500)
			return
		}
		sent <- got
		_, _ = w.Write([]byte(`{"stored":true}`))
	}))
	defer service.Close()
	var err error
	a.Gallery, err = galleryreview.New(strings.TrimPrefix(service.URL, "http://"), "photos.test", strings.Repeat("X", 48))
	require.NoError(t, err)
	router := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	post := func(action galleryreview.Action, want int) {
		t.Helper()
		data, err := json.Marshal(action)
		require.NoError(t, err)
		res := mobileRequest(router, "POST", "/mobile/v1/review/gallery/action", token, string(data))
		require.Equal(t, want, res.Code, string(data))
		if want == 200 {
			require.Len(t, sent, 1)
			require.Equal(t, action, <-sent)
		} else {
			require.Empty(t, sent)
		}
	}
	for _, kind := range []string{"people", "places"} {
		for _, value := range []string{"none", "inapplicable", "unknown", "skip", "[]"} {
			action := galleryreview.Action{
				ID: strings.Repeat("a", 64), Revision: strings.Repeat("b", 64),
				Kind: kind, Key: uuid.NewString(), Op: "edit", Value: value, IDs: []string{},
			}
			if value == "skip" && kind == "places" {
				post(action, 400)
				action.Op, action.IDs = "answer", nil
				post(action, 400)
				continue
			}
			post(action, 200)
			post(action, 200)
			action.Target = uuid.NewString()
			post(action, 400)
			action.Target, action.IDs = "", []string{uuid.NewString()}
			post(action, 400)
			action.IDs = nil
			post(action, 400)
			action.Key, action.Op = uuid.NewString(), "answer"
			if value == "[]" {
				post(action, 400)
			} else {
				post(action, 200)
				action.Op, action.Value, action.Target, action.Key = "undo", "", action.Key, uuid.NewString()
				post(action, 200)
			}
		}
	}
}

type galleryNamesakes struct {
	*progressMarksStore
	people diaryreview.People
}

func (s galleryNamesakes) SyncPeople(context.Context, diaryreview.PersonVault, []diaryreview.PersonLink, bool) (diaryreview.People, error) {
	return s.people, nil
}

func TestGalleryDirectoryNamesakes(t *testing.T) {
	a := testApp(t)
	a.Core = &progressVault{}
	first, second := uuid.NewString(), uuid.NewString()
	a.Review = galleryNamesakes{
		progressMarksStore: &progressMarksStore{testReviewStore: newTestReviewStore()},
		people: diaryreview.People{
			Names: []string{"Женя"}, Identities: map[string][]string{"Женя": {first, second, first}},
			Aliases: map[string]string{"тайна": "Женя"},
		},
	}
	a.Gallery = &galleryreview.Client{}
	router := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	get := func(query string, code int) string {
		t.Helper()
		res := mobileRequest(router, "GET", "/mobile/v1/review/gallery/directory"+query, token, "")
		require.Equal(t, code, res.Code)
		return res.Body.String()
	}
	require.JSONEq(t, `{"people":[{"name":"Женя","id":""}],"places":[]}`, get("", 200))
	require.JSONEq(t, `{"people":[{"name":"Женя","id":"`+first+`"},{"name":"Женя","id":"`+second+`"}],"places":[]}`, get("?identities=true", 200))
	get("?identities=bad", 400)
	get("?identities=true&identities=true", 400)
}

func TestGalleryArchiveUnmarked(t *testing.T) {
	id, revision := strings.Repeat("a", 64), strings.Repeat("b", 64)
	empty := galleryreview.Assignment{Revision: revision, State: "empty", Values: []string{}, IDs: []string{}}
	photo := galleryreview.Photo{ID: id, People: empty, Places: empty, Tags: []string{"Старый тег"}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method != "GET" || r.URL.Path != "/api/notes/archive" || q.Get("people") != "unmarked" ||
			q.Get("tag") != "Старый тег" || q.Get("period") != "2024" || q.Get("limit") != "1" {
			t.Error("archive filter lost")
			w.WriteHeader(500)
			return
		}
		p := photo
		cursor := ""
		switch q.Get("cursor") {
		case "":
			p.People.State, cursor = "none", "second"
		case "second":
			p.People.State, cursor = "inapplicable", "third"
		case "third":
			p.People.State, p.People.Skipped = "inapplicable", true
		case "conflict":
			p.People.State, p.People.ConfirmedConflict = "none", true
		case "skipped-conflict":
			p.People.State, p.People.Skipped, p.People.ConfirmedConflict = "inapplicable", true, true
		case "place-conflict":
			p.People.State, p.Places.ConfirmedConflict = "none", true
		case "unknown", "later", "empty":
			p.People.State = galleryreview.AssignmentState(q.Get("cursor"))
		case "legacy":
			p.People.State = ""
		case "selected":
			p.People.State, p.People.Values, p.People.IDs = "selected", []string{"Женя"}, []string{""}
		case "badskip":
			p.People.State, p.People.Skipped = "none", true
		case "place":
			p.People.State, p.Places.State, p.Places.Skipped = "none", "inapplicable", true
		default:
			t.Error("unexpected cursor")
		}
		_ = json.NewEncoder(w).Encode(galleryreview.ArchivePage{Photos: []galleryreview.Photo{p}, NextCursor: cursor})
	}))
	defer server.Close()
	a := testApp(t)
	var err error
	a.Gallery, err = galleryreview.New(strings.TrimPrefix(server.URL, "http://"), "photos.test", strings.Repeat("X", 48))
	require.NoError(t, err)
	router := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	get := func(query string, status int) string {
		t.Helper()
		res := mobileRequest(router, "GET", "/mobile/v1/review/gallery/archive?"+query, token, "")
		require.Equal(t, status, res.Code, query)
		return res.Body.String()
	}
	for _, query := range []string{"people=", "people=%xx", "people=skipped", "people=unmarked&people=unmarked", "id=" + id + "&people=unmarked"} {
		get(query, 400)
	}
	query := "people=unmarked&period=2024&tag=" + url.QueryEscape("Старый тег") + "&limit=1&cursor="
	cursor := ""
	for _, state := range []galleryreview.AssignmentState{"none", "inapplicable", "inapplicable"} {
		raw := get(query+cursor, 200)
		var page galleryreview.ArchivePage
		require.NoError(t, json.Unmarshal([]byte(raw), &page))
		require.Len(t, page.Photos, 1)
		want := photo
		want.People.State, want.People.Skipped = state, cursor == "third"
		require.Equal(t, want, page.Photos[0])
		if cursor != "third" {
			require.NotContains(t, raw, "skipped")
		}
		cursor = page.NextCursor
	}
	require.Empty(t, cursor)
	for _, value := range []string{"conflict", "skipped-conflict"} {
		raw := get(query+value, 200)
		require.Contains(t, raw, `"confirmed_conflict":true`)
		var page galleryreview.ArchivePage
		require.NoError(t, json.Unmarshal([]byte(raw), &page))
		want := photo
		want.People.State, want.People.ConfirmedConflict = "none", true
		if value == "skipped-conflict" {
			want.People.State, want.People.Skipped = "inapplicable", true
		}
		require.Equal(t, []galleryreview.Photo{want}, page.Photos)
	}
	for _, bad := range []string{"empty", "unknown", "later", "selected", "legacy", "badskip", "place", "place-conflict"} {
		get(query+bad, 503)
	}
}
