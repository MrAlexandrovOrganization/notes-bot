package webapp

import (
	"context"
	"encoding/json"
	"sync/atomic"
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

func TestDayWithInlineReview(t *testing.T) {
	a := testApp(t)
	const date = "30-Dec-2025"
	core := &noteEditingCore{fakeCore: newFakeCore(), revision: "original", content: "С Ириной в Аксиоме."}
	core.notes[date] = "rendered note"
	core.dirs["Tags/People"] = []clients.DirEntry{{Name: "Ирина А.md"}}
	store := reviewWithHistory{testReviewStore: newTestReviewStore(), history: []diarytext.PlaceStat{{Label: "Аксиом", Visits: 3}}}
	store.daily[date] = map[string]diaryreview.Action{"people": {Key: "saved", Op: "answer", Value: `["Ирина А"]`}}
	a.Core, a.Review = core, store
	router := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	const day = "/mobile/v1/day?date=" + date
	get := func(path string) map[string]json.RawMessage {
		t.Helper()
		res := mobileRequest(router, "GET", path, token, "")
		require.Equal(t, 200, res.Code)
		require.Equal(t, "no-store", res.Header().Get("Cache-Control"))
		var page map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &page))
		require.JSONEq(t, `"rendered note"`, string(page["content"]))
		return page
	}
	require.NotContains(t, get(day), "review")
	require.NotContains(t, get(day+"&review=0"), "review")
	require.Nil(t, core.last)
	inline := get(day + "&review=1")
	standalone := mobileRequest(router, "GET", "/mobile/v1/review/day?date="+date, token, "")
	require.JSONEq(t, standalone.Body.String(), string(inline["review"]))
	var review dayReview
	require.NoError(t, json.Unmarshal(inline["review"], &review))
	require.Equal(t, diarytext.Digest(core.content), review.Revision)
	require.Equal(t, []string{"Ирина А"}, review.Directory)
	require.Equal(t, "saved", review.People.Key)
	require.Equal(t, []string{"Аксиом"}, review.Places.Options)
	// A failed review read or a disabled review store still leaves the note usable.
	store.daily[date]["people"] = diaryreview.Action{Op: "answer", Value: "malformed"}
	require.NotContains(t, get(day+"&review=1"), "review")
	a.Review = nil
	require.NotContains(t, get(day+"&review=1"), "review")
}

type progressMarksStore struct {
	testReviewStore
	reads, scans int
}

func (s *progressMarksStore) Daily(ctx context.Context, dates []string) (map[string]map[string]diaryreview.Action, error) {
	s.reads++
	return s.testReviewStore.Daily(ctx, dates)
}
func (s *progressMarksStore) SyncPeople(_ context.Context, _ diaryreview.PersonVault, _ []diaryreview.PersonLink, create bool) (diaryreview.People, error) {
	if create {
		panic("a read must never create a file")
	}
	s.scans++
	return diaryreview.People{Names: []string{"private directory"}}, nil
}
func (s *progressMarksStore) QueueGalleryPeople(context.Context, string, int) error {
	panic("unexpected gallery write")
}

type progressVault struct {
	*progressCore
	diaryreview.PersonVault
	reads atomic.Int32
}

func (c *progressVault) ReadNoteEdit(ctx context.Context, target *pb.NoteEditTarget) (*pb.ReadMarkdownResponse, error) {
	c.reads.Add(1)
	return c.progressCore.ReadNoteEdit(ctx, target)
}

func TestProgressInlineMarks(t *testing.T) {
	a := testApp(t)
	const d1, d2 = "31-Dec-2025", "29-Dec-2025"
	core := &progressVault{progressCore: &progressCore{&noteEditingCore{fakeCore: newFakeCore()}, map[string]string{d1: "private first", d2: "private last"}}}
	core.existingDates = []string{d2, "30-Dec-2025", d1}
	s := &progressMarksStore{testReviewStore: newTestReviewStore()}
	for _, day := range []string{d1, d2} {
		s.daily[day] = map[string]diaryreview.Action{"people": {Key: day, Op: "answer", Value: `["Ира"]`}}
	}
	s.daily[d2]["places"] = diaryreview.Action{Key: "place", Op: "answer", Value: `["Кафе"]`}
	a.Core, a.Review = core, s
	router := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	const path = "/mobile/v1/review/progress"
	get := func(query string) reviewProgressPage {
		t.Helper()
		res := mobileRequest(router, "GET", path+query, token, "")
		require.Equal(t, 200, res.Code)
		for _, key := range []string{"private", "directory", "options", "excerpt"} {
			require.NotContains(t, res.Body.String(), key)
		}
		var page reviewProgressPage
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &page))
		return page
	}
	page := get("?review=1")
	require.Equal(t, int32(3), core.reads.Load())
	require.Equal(t, 1, s.reads)
	require.Equal(t, 1, s.scans)
	require.Len(t, page.Reviews, 2)
	for i, day := range page.Reviews {
		require.Equal(t, page.Days[i].Date, day.Date)
		require.Equal(t, diarytext.Digest(core.content[day.Date]), day.Revision)
		require.Equal(t, day.Date, day.People.Key)
		require.Equal(t, []string{"Ира"}, day.People.Values)
	}
	require.Equal(t, []string{}, page.Reviews[0].Places.Values)
	require.Equal(t, []string{"Кафе"}, page.Reviews[1].Places.Values)
	require.Equal(t, "place", page.Reviews[1].Places.Key)
	require.Nil(t, get("").Reviews)
	require.Equal(t, []dayReview{}, get("?review=1&cursor="+d2).Reviews)
	require.Equal(t, 1, s.scans)
}

func TestDayReviewLateUndoAfterAnotherClientEdit(t *testing.T) {
	a := testApp(t)
	core := &noteEditingCore{fakeCore: newFakeCore(), content: "First", revision: "first"}
	store := newTestReviewStore()
	a.Core, a.Review = core, store
	edit := func(req editDayRequest) error { return a.editDayReview(t.Context(), req) }
	first := editDayRequest{Key: uuid.NewString(), Date: "01-Jan-2026", Kind: "places", Revision: diarytext.Digest(core.content), Value: new(`["Парк"]`)}
	require.NoError(t, edit(first))
	core.content = "Updated"
	clear := editDayRequest{Key: uuid.NewString(), Date: first.Date, Kind: first.Kind, Revision: diarytext.Digest(core.content), Expected: first.Key, Value: new("")}
	require.NoError(t, edit(clear))
	next := clear
	next.Expected, next.Key, next.Value = clear.Key, uuid.NewString(), new(`["Музей"]`)
	require.NoError(t, edit(next))
	core.content = "Changed again"
	require.NoError(t, edit(clear))
	changed := clear
	changed.Expected = next.Key
	require.ErrorIs(t, edit(changed), diaryreview.ErrConflict)
	changed = clear
	changed.Value = new("none")
	require.ErrorIs(t, edit(changed), diaryreview.ErrConflict)
	changed = clear
	changed.Key = uuid.NewString()
	changed.Revision = diarytext.Digest(core.content)
	require.ErrorIs(t, edit(changed), diaryreview.ErrConflict)
	require.Len(t, store.seen, 3)
	require.Equal(t, next.Key, store.daily[first.Date][first.Kind].Key)
	require.Equal(t, *next.Value, store.daily[first.Date][first.Kind].Value)
}
