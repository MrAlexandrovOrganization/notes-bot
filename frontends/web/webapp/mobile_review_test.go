package webapp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"notes-bot/frontends/telegram/clients"
	"notes-bot/internal/diaryreview"
	"notes-bot/internal/diarytext"
)

type testReviewStore struct {
	seen   map[string]diaryreview.Action
	hidden map[string]bool
	daily  map[string]map[string]diaryreview.Action
}

func newTestReviewStore() testReviewStore {
	return testReviewStore{map[string]diaryreview.Action{}, map[string]bool{}, map[string]map[string]diaryreview.Action{}}
}
func (s testReviewStore) PlaceHistory(context.Context, string) ([]diarytext.PlaceStat, error) {
	return nil, nil
}
func (s testReviewStore) Daily(_ context.Context, _ []string) (map[string]map[string]diaryreview.Action, error) {
	return s.daily, nil
}
func (s testReviewStore) EditDay(ctx context.Context, a diaryreview.Action, expected string) error {
	if s.daily[a.Date][a.Kind].Key != expected {
		return diaryreview.ErrConflict
	}
	return s.Apply(ctx, a)
}
func (s testReviewStore) Blocked(context.Context, []string) (map[string]bool, error) {
	return s.hidden, nil
}
func (s testReviewStore) BindDayUndo(_ context.Context, a diaryreview.Action) (diaryreview.Action, error) {
	target, ok := s.seen[a.Target]
	if !ok || target.Date != a.Date || target.Kind != a.Kind || (target.Op != "answer" && target.Op != "later") {
		return diaryreview.Action{}, diaryreview.ErrConflict
	}
	a.ID, a.Revision = target.ID, target.Revision
	return a, nil
}
func (s testReviewStore) Replay(_ context.Context, a diaryreview.Action) (bool, error) {
	prev, ok := s.seen[a.Key]
	if ok && prev != a {
		return false, diaryreview.ErrConflict
	}
	return ok, nil
}
func (s testReviewStore) Apply(_ context.Context, a diaryreview.Action) error {
	s.seen[a.Key] = a
	if a.Kind == "" {
		s.hidden[a.ID] = a.Op != "undo"
	} else {
		if s.daily[a.Date] == nil {
			s.daily[a.Date] = map[string]diaryreview.Action{}
		}
		a.Deferred = a.Op == "later"
		s.daily[a.Date][a.Kind] = a
	}
	return nil
}

func TestReviewMobile(t *testing.T) {
	a := testApp(t)
	core := &noteEditingCore{fakeCore: newFakeCore(), revision: "source"}
	core.existingDates = []string{"01-Jan-2026", "02-Jan-2026", "bad", "30-Dec-2025", "30-Dec-2025"}
	const prose = "Рассказ про вечерний поход с друзьями в театр"
	for i := range 39 {
		core.content += fmt.Sprintf("%s номер %03d.\n\n", prose, i)
	}
	core.content += "#idea " + prose
	store := newTestReviewStore()
	a.Core = core
	a.Review = store
	router := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	const path = "/mobile/v1/review/"
	for _, endpoint := range []string{"cards", "action", "day", "progress"} {
		method := http.MethodGet
		if endpoint == "action" {
			method = http.MethodPost
		}
		require.Equal(t, 401, mobileRequest(router, method, path+endpoint, "", "").Code)
		req := httptest.NewRequest(method, path+endpoint, nil)
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: a.signSession(newSessionID(), time.Now().Add(time.Hour))})
		web := httptest.NewRecorder()
		a.NewRouter().ServeHTTP(web, req)
		require.Equal(t, 404, web.Code)
	}
	for _, bad := range []string{"?limit=-1", "?limit=0", "?limit=102", "?cursor=abc", "?limit=abc"} {
		require.Equal(t, 400, mobileRequest(router, "GET", path+"cards"+bad, token, "").Code)
	}
	load := func(query string) reviewPage {
		t.Helper()
		response := mobileRequest(router, "GET", path+"cards"+query, token, "")
		require.Equal(t, 200, response.Code)
		require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
		require.NotContains(t, response.Body.String(), "#idea")
		var page reviewPage
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &page))
		return page
	}
	first := load("")
	require.Len(t, first.Cards, 31)
	require.True(t, first.More)
	require.NotEmpty(t, first.Cursor)
	card := first.Cards[11]
	require.Equal(t, "30-Dec-2025", card.Date)
	require.Equal(t, diarytext.Digest(core.content), card.Revision)
	act := func(action diaryreview.Action, want int) {
		t.Helper()
		data, err := json.Marshal(action)
		require.NoError(t, err)
		response := mobileRequest(router, "POST", path+"action", token, string(data))
		require.Equal(t, want, response.Code)
		require.NotContains(t, response.Body.String(), prose)
		if want == 200 {
			require.JSONEq(t, `{"stored":true}`, response.Body.String())
		}
	}
	a1 := diaryreview.Action{Key: uuid.NewString(), Op: "answer", Value: "none", ID: card.ID, Revision: card.Revision, Date: card.Date}
	act(a1, 200)
	second := load("?cursor=" + first.Cursor)
	require.Len(t, second.Cards, 8)
	require.False(t, second.More)
	for _, x := range second.Cards {
		require.NotContains(t, first.Cards, x)
	}
	all := load("?limit=101")
	require.Len(t, all.Cards, 38)
	require.NotContains(t, all.Cards, card)
	core.content += "\n\nдругая запись"
	act(a1, 200)
	changed := a1
	changed.Value = "unknown"
	act(changed, 409)
	changed.Key = uuid.NewString()
	act(changed, 409)
	changed.Revision = diarytext.Digest(core.content)
	changed.ID = strings.Repeat("a", 64)
	act(changed, 409)
	changed.Value = prose
	act(changed, 400)
	require.Len(t, store.seen, 1)
	act(diaryreview.Action{Key: uuid.NewString(), Op: "undo", Target: a1.Key, ID: card.ID, Date: card.Date, Revision: card.Revision}, 200)
	require.Len(t, load("?limit=101").Cards, 39)
	require.Equal(t, "source", core.revision)
}

func TestReviewPagedEmptyDays(t *testing.T) {
	a := testApp(t)
	core := &noteEditingCore{fakeCore: newFakeCore()}
	for i := 1; i <= 26; i++ {
		core.existingDates = append(core.existingDates, fmt.Sprintf("%02d-Dec-2025", i))
	}
	a.Core = core
	a.Review = testReviewStore{}
	cursor, ok := parseReviewCursor("")
	require.True(t, ok)
	for i := range 3 {
		page, err := a.reviewBatch(t.Context(), cursor, 31, reviewTags)
		require.NoError(t, err)
		require.Empty(t, page.Cards)
		require.Equal(t, i < 2, page.More)
		if page.More {
			cursor, ok = parseReviewCursor(page.Cursor)
			require.True(t, ok)
		}
	}
}

func TestReviewDayKindsAndLegacyQueue(t *testing.T) {
	a := testApp(t)
	core := &noteEditingCore{fakeCore: newFakeCore(), revision: "original"}
	core.existingDates = []string{"30-Dec-2025", "01-Jan-2026"}
	core.content = "С Ириной на работе обсуждали, как завтра попасть в зал. Ещё вспомнили кафе «Волна»."
	core.dirs["Tags/People"] = []clients.DirEntry{{Name: "Ирина А.md"}, {Name: "Ирина Б.md"}, {Name: "Ирина В.txt"}, {Name: "Ирина Г.md", IsDir: true}}
	store := newTestReviewStore()
	a.Core = core
	a.Review = store
	router := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	const path = "/mobile/v1/review/"
	get := func(q string) reviewPage {
		t.Helper()
		r := mobileRequest(router, "GET", path+"cards?"+q, token, "")
		require.Equal(t, 200, r.Code)
		var page reviewPage
		require.NoError(t, json.Unmarshal(r.Body.Bytes(), &page))
		return page
	}
	send := func(action diaryreview.Action, code int) {
		t.Helper()
		b, err := json.Marshal(action)
		require.NoError(t, err)
		require.Equal(t, code, mobileRequest(router, "POST", path+"action", token, string(b)).Code)
	}
	require.Equal(t, 400, mobileRequest(router, "GET", path+"cards?kinds=bad", token, "").Code)
	tags := get("").Cards
	require.Len(t, tags, 1)
	require.Empty(t, tags[0].Kind)
	require.Equal(t, tags, get("kinds=tags").Cards)
	people := get("kinds=people").Cards
	places := get("kinds=places").Cards
	require.Len(t, people, 1)
	require.Len(t, places, 1)
	p, m := people[0], places[0]
	require.Equal(t, "people", p.Kind)
	require.Equal(t, "places", m.Kind)
	require.NotEqual(t, p.ID, m.ID)
	require.Equal(t, []string{"Ирина А", "Ирина Б"}, p.Options)
	require.Equal(t, []string{"Работа", "Спортзал", "Волна"}, m.Options)
	var seen []reviewCard
	q := "kinds=all&limit=1"
	for range 3 {
		page := get(q)
		require.Len(t, page.Cards, 1)
		seen = append(seen, page.Cards[0])
		q = "kinds=all&limit=1&cursor=" + page.Cursor
	}
	require.ElementsMatch(t, []reviewCard{tags[0], p, m}, seen)
	act := diaryreview.Action{Key: uuid.NewString(), Op: "answer", Date: p.Date, Revision: p.Revision, ID: p.ID, Kind: m.Kind, Value: `["Ирина Б","Лена"]`}
	send(act, 409)
	act.Kind = p.Kind
	send(act, 200)
	send(act, 200)
	require.ElementsMatch(t, []reviewCard{tags[0], m}, get("kinds=all").Cards)
	place := diaryreview.Action{Key: uuid.NewString(), Op: "answer", Date: m.Date, Revision: m.Revision, ID: m.ID, Kind: m.Kind, Value: `["Работа","Своя площадка"]`}
	send(place, 200)
	require.Equal(t, tags, get("kinds=all").Cards)
	send(diaryreview.Action{Key: uuid.NewString(), Op: "undo", Date: m.Date, Revision: m.Revision, ID: m.ID, Kind: m.Kind, Target: place.Key}, 200)
	require.Equal(t, places, get("kinds=places").Cards)
	core.content += "\nЕщё одна строка."
	send(act, 200)
	place.Key = uuid.NewString()
	send(place, 409)
	require.Empty(t, get("kinds=people").Cards)
	refreshed := get("kinds=places").Cards
	require.Len(t, refreshed, 1)
	require.NotEqual(t, m.ID, refreshed[0].ID)
	core.content = "#idea Быть дома"
	require.Empty(t, get("").Cards)
	require.Len(t, get("kinds=all").Cards, 1)
	core.content = " \n"
	require.Empty(t, get("kinds=all").Cards)
	require.Equal(t, "original", core.revision)
}
