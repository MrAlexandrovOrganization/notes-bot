package webapp

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"notes-bot/frontends/telegram/clients"
	"notes-bot/internal/diaryreview"
	"notes-bot/internal/diarytext"
	pb "notes-bot/proto/notes"
)

func TestDayReviewEditor(t *testing.T) {
	a := testApp(t)
	core := &noteEditingCore{fakeCore: newFakeCore(), revision: "missing:today"}
	core.dirs["Tags/People"] = []clients.DirEntry{{Name: "Ирина А.md"}, {Name: "Вера.md"}, {Name: "other.txt"}, {Name: "Sub.md", IsDir: true}}
	store := newTestReviewStore()
	a.Core, a.Review = core, store
	router := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	const path = "/mobile/v1/review/day"
	const date = "01-Jan-2026"
	load := func() dayReview {
		t.Helper()
		r := mobileRequest(router, "GET", path+"?date="+date, token, "")
		require.Equal(t, 200, r.Code)
		require.Equal(t, "no-store", r.Header().Get("Cache-Control"))
		var day dayReview
		require.NoError(t, json.Unmarshal(r.Body.Bytes(), &day))
		require.Equal(t, date, day.Date)
		require.NotNil(t, day.People.Options)
		require.NotNil(t, day.Places.Values)
		return day
	}
	post := func(req editDayRequest, want int) {
		t.Helper()
		body, err := json.Marshal(req)
		require.NoError(t, err)
		r := mobileRequest(router, "POST", path, token, string(body))
		require.Equal(t, want, r.Code)
		if want == 200 {
			require.JSONEq(t, `{"stored":true}`, r.Body.String())
		}
	}
	require.Equal(t, 401, mobileRequest(router, "POST", path, "", "").Code)
	for _, bad := range []string{"", "02-Jan-2026", "01-jan-2026", "31-Feb-2025"} {
		require.Equal(t, 400, mobileRequest(router, "GET", path+"?date="+bad, token, "").Code)
	}
	first := load()
	require.Equal(t, "empty", first.People.State)
	require.Equal(t, []string{"Вера", "Ирина А"}, first.Directory)
	req := editDayRequest{Key: uuid.NewString(), Date: date, Revision: first.Revision, Kind: "people"}
	post(req, 400)
	req.Value = new(`["Ирина А","Даша"]`)
	post(req, 200)
	core.content, core.revision = "С Ириной на работе", "second"
	post(req, 200)
	second := load()
	require.Equal(t, req.Key, second.People.Key)
	require.Equal(t, "selected", second.People.State)
	require.Equal(t, []string{"Ирина А", "Даша"}, second.People.Values)
	require.Equal(t, []string{"Ирина А"}, second.People.Options)
	require.Contains(t, second.Places.Options, "Работа")
	req.Key, req.Expected, req.Value = uuid.NewString(), req.Key, new("none")
	post(req, 409) // Text changed while editing.
	req.Revision = second.Revision
	post(req, 200)
	require.Equal(t, "none", load().People.State)
	req.Key = uuid.NewString()
	post(req, 409) // Stale answer key.
	req.Expected, req.Value = load().People.Key, new("unknown")
	post(req, 200)
	require.Equal(t, "unknown", load().People.State)
	core.content += " и в зале"
	req.Key, req.Revision, req.Expected, req.Value = uuid.NewString(), load().Revision, req.Key, new("")
	post(req, 200)
	post(req, 200)
	last := load()
	require.Equal(t, "empty", last.People.State)
	require.Equal(t, req.Key, last.People.Key)
	require.Empty(t, last.Places.Key)
	require.Len(t, store.seen, 4)
	require.Equal(t, "second", core.revision)
}

type progressCore struct {
	*noteEditingCore
	content map[string]string
}

func (c *progressCore) ReadNoteEdit(_ context.Context, target *pb.NoteEditTarget) (*pb.ReadMarkdownResponse, error) {
	return &pb.ReadMarkdownResponse{Content: c.content[target.GetDate()], Revision: "source"}, nil
}

func TestReviewProgress(t *testing.T) {
	a := testApp(t)
	core := &progressCore{&noteEditingCore{fakeCore: newFakeCore()}, map[string]string{}}
	store := newTestReviewStore()
	a.Core, a.Review = core, store
	core.existingDates = []string{"01-Jan-2026", "02-Jan-2026", "bad", "30-Dec-2025"}
	today, err := a.reviewToday(t.Context())
	require.NoError(t, err)
	for i := progressBatchSize + 2; i > 0; i-- {
		d := today.AddDate(0, 0, -i).Format(reviewDate)
		core.existingDates = append(core.existingDates, d)
		if i > progressBatchSize {
			core.content[d] = "private"
		}
	}
	router := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	const path = "/mobile/v1/review/progress?cursor="
	for _, bad := range []string{"bad", "01-Jan-2026"} {
		require.Equal(t, 400, mobileRequest(router, "GET", path+bad, token, "").Code)
	}
	get := func(cursor string) reviewProgressPage {
		t.Helper()
		r := mobileRequest(router, "GET", path+cursor, token, "")
		require.Equal(t, 200, r.Code)
		require.NotContains(t, r.Body.String(), "private")
		var page reviewProgressPage
		require.NoError(t, json.Unmarshal(r.Body.Bytes(), &page))
		return page
	}
	first := get("")
	require.True(t, first.More)
	require.Equal(t, []dayProgress{}, first.Days)
	d1 := today.AddDate(0, 0, -progressBatchSize-1).Format(reviewDate)
	d2 := today.AddDate(0, 0, -progressBatchSize-2).Format(reviewDate)
	core.existingDates = append(core.existingDates, d2)
	store.daily[d1] = map[string]diaryreview.Action{"people": {Op: "answer", Value: "none"}, "places": {Op: "answer", Value: `["private"]`}}
	store.daily[d2] = map[string]diaryreview.Action{"people": {Op: "later", Deferred: true}, "places": {Op: "answer", Value: "unknown"}}
	last := get(first.Cursor)
	require.False(t, last.More)
	require.Equal(t, []dayProgress{{d1, "none", "selected"}, {d2, "later", "unknown"}}, last.Days)
}

type reviewWithHistory struct {
	testReviewStore
	history []diarytext.PlaceStat
	err     error
}

func (s reviewWithHistory) PlaceHistory(_ context.Context, date string) ([]diarytext.PlaceStat, error) {
	if date != "30-Dec-2025" {
		return nil, diaryreview.ErrInvalid
	}
	return s.history, s.err
}

func TestDayPlaceOptions(t *testing.T) {
	a := testApp(t)
	core := &noteEditingCore{fakeCore: newFakeCore(), revision: "original"}
	a.Core = core
	s := reviewWithHistory{testReviewStore: newTestReviewStore(), history: []diarytext.PlaceStat{
		{Label: "Дом", Visits: 10, NearestDays: 2},
		{Label: "Аксиом", Visits: 1, NearestDays: 50},
	}}
	a.Review = s
	router := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	get := func() dayReview {
		t.Helper()
		res := mobileRequest(router, "GET", "/mobile/v1/review/day?date=30-Dec-2025", token, "")
		require.Equal(t, 200, res.Code)
		var day dayReview
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &day))
		return day
	}
	blank := get()
	require.Equal(t, []string{"Дом", "Аксиом"}, blank.Places.Options)
	require.Empty(t, blank.Places.Values)
	require.Equal(t, "empty", blank.Places.State)
	core.content = "Вечером был в Аксиоме и в кафе «Волна»."
	day := get()
	require.Equal(t, []string{"Аксиом", "Дом", "Волна"}, day.Places.Options)
	require.Empty(t, day.People.Options)
	require.Empty(t, s.seen)
	s.err = context.DeadlineExceeded
	a.Review = s
	require.Equal(t, []string{"Аксиоме", "Волна"}, get().Places.Options)
}
