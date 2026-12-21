package webapp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"notes-bot/frontends/telegram/clients"
	notes "notes-bot/proto/notes"
	pb "notes-bot/proto/notifications"
)

type plannerCore struct{ *fakeCore }

func (c plannerCore) TrackTask(_ context.Context, date string, index int, title string) (*clients.Task, error) {
	for _, task := range c.tasks[date] {
		if task.Index == index && task.Text == title {
			task.ID = "f05b8ead-262f-4866-a110-d759ed5c03ef"
			return task, nil
		}
	}
	return nil, status.Error(codes.Aborted, "changed")
}

type plannerStub struct {
	saved   *pb.SaveCalendarEventRequest
	deleted *pb.DeleteCalendarEventRequest
}

func (s *plannerStub) ListCalendarEvents(_ context.Context, r *pb.ListCalendarEventsRequest, _ ...grpc.CallOption) (*pb.ListCalendarEventsResponse, error) {
	out := &pb.ListCalendarEventsResponse{}
	if s.saved != nil && r.UserId == s.saved.UserId {
		out.Events = []*pb.CalendarEvent{s.saved.Event}
	}
	return out, nil
}
func (s *plannerStub) SaveCalendarEvent(_ context.Context, r *pb.SaveCalendarEventRequest, _ ...grpc.CallOption) (*pb.CalendarEvent, error) {
	if r.Event.Version != 0 {
		return nil, status.Error(codes.Aborted, "changed")
	}
	s.saved = r
	return r.Event, nil
}
func (s *plannerStub) DeleteCalendarEvent(_ context.Context, r *pb.DeleteCalendarEventRequest, _ ...grpc.CallOption) (*pb.SuccessResponse, error) {
	s.deleted = r
	return &pb.SuccessResponse{Success: true}, nil
}

func TestPlannerEmbeddedCalendar(t *testing.T) {
	a := testApp(t)
	a.Cfg.RootID = 141
	a.Cfg.TimezoneOffsetHours = 3
	core := plannerCore{newFakeCore()}
	core.tasks["21-Dec-2026"] = []*clients.Task{{Text: "Прогулка", Index: 2}, {Text: "Закрыто", State: notes.TaskState_TASK_STATE_COMPLETED}}
	store := new(plannerStub)
	a.Core, a.Calendar = core, store
	router := a.NewRouter()
	request := func(path, body, origin string) *httptest.ResponseRecorder {
		method := http.MethodGet
		if body != "" {
			method = http.MethodPost
		}
		r := httptest.NewRequest(method, "https://notes.invalid/automations/planner"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if origin != "" {
			r.Header.Set("Origin", origin)
			r.AddCookie(&http.Cookie{Name: automationCookieName, Value: a.signSession(automationSessionPrefix+newSessionID(), time.Now().Add(time.Hour))})
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	const origin = "https://notes.invalid"
	require.Equal(t, 303, request("/data", "", "").Code)
	page := request("", "", origin)
	require.Equal(t, 200, page.Code)
	require.Contains(t, page.Body.String(), "planner.js")
	require.Contains(t, page.Body.String(), `data-embedded="true"`)
	require.NotContains(t, page.Body.String(), "notes-tabs")
	const path = "/data?date=2026-12-21"
	data := request(path, "", origin)
	require.Contains(t, data.Body.String(), "Прогулка")
	require.NotContains(t, data.Body.String(), "Закрыто")
	require.Empty(t, core.ensuredNote)
	require.Equal(t, 400, request("/data?date=bad", "", origin).Code)
	const payload = `{"title":"В парк","start_unix":1797883200,"end_unix":1797886800,"task_date":"21-Dec-2026","task_title":"Прогулка","task_index":2,"reminder_minutes":15}`
	require.Equal(t, 403, request("/save", payload, "https://other.invalid").Code)
	require.Equal(t, 400, request("/save", `{"user_id":2}`, origin).Code)
	require.Equal(t, 409, request("/save", strings.Replace(payload, "Прогулка", "Старая", 1), origin).Code)
	require.Nil(t, store.saved)
	saved := request("/save", payload, origin)
	require.Equal(t, 200, saved.Code)
	require.EqualValues(t, 141, store.saved.UserId)
	require.EqualValues(t, 3, store.saved.Event.TzOffset)
	require.NotEmpty(t, store.saved.Event.TaskId)
	require.Contains(t, request(path, "", origin).Body.String(), store.saved.Event.Id)
	require.Equal(t, 409, request("/save", `{"version":3}`, origin).Code)
	key, _ := json.Marshal(map[string]any{"id": store.saved.Event.Id, "version": 1})
	require.Equal(t, 200, request("/delete", string(key), origin).Code)
	require.EqualValues(t, 141, store.deleted.UserId)
	require.Equal(t, store.saved.Event.Id, store.deleted.Id)
	require.Len(t, core.tasks["21-Dec-2026"], 2)
}

func TestPlannerWindow(t *testing.T) {
	day := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ view, start, end string }{
		{"day", "2026-03-01", "2026-03-02"}, {"week", "2026-02-23", "2026-03-02"}, {"month", "2026-02-23", "2026-04-06"},
	} {
		from, to, ok := plannerWindow(day, tc.view, 3)
		require.True(t, ok)
		require.Equal(t, tc.start, from.Format(time.DateOnly))
		require.Equal(t, tc.end, to.Format(time.DateOnly))
		require.Equal(t, 21, from.UTC().Hour())
	}
	_, _, ok := plannerWindow(day, "year", 3)
	require.False(t, ok)
}

type testPlannerHistory struct {
	clients.SearchService
	err error
}

func (h testPlannerHistory) CompletedTasks(_ context.Context, from, until string) ([]clients.CompletedTask, error) {
	return []clients.CompletedTask{{Title: "Проверено", Date: from}}, h.err
}

func TestPlannerHistoryOptional(t *testing.T) {
	a := testApp(t)
	a.Core = newFakeCore()
	a.Calendar = new(plannerStub)
	for _, fail := range []bool{false, true} {
		h := testPlannerHistory{}
		if fail {
			h.err = context.DeadlineExceeded
		}
		a.Search = h
		w := httptest.NewRecorder()
		a.plannerData(w, httptest.NewRequest("GET", "/automations/planner/data?date=2020-03-01&view=week", nil))
		require.Equal(t, 200, w.Code)
		var result struct {
			HistoryUnavailable bool                    `json:"history_unavailable"`
			Completed          []clients.CompletedTask `json:"completed"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		require.Equal(t, fail, result.HistoryUnavailable)
		if !fail {
			require.Equal(t, "2020-02-24", result.Completed[0].Date)
		} else {
			require.Empty(t, result.Completed)
		}
	}
}

func TestCalendarJournalEntry(t *testing.T) {
	a := testApp(t)
	a.Cfg.TimezoneOffsetHours = 3
	core := newFakeCore()
	core.existingDates = []string{"29-Nov-2026", "30-Nov-2026", "21-Dec-2026", "03-Jan-2027", "04-Jan-2027"}
	a.Core, a.Calendar = core, new(plannerStub)
	router := a.NewRouter()
	get := func(path string) string {
		req := httptest.NewRequest(http.MethodGet, "https://notes.invalid"+path, nil)
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: a.signSession(newSessionID(), time.Now().Add(time.Hour))})
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		return rec.Body.String()
	}
	page := get("/calendar?date=2026-12-21")
	require.Contains(t, page, "pl-journal")
	require.Contains(t, page, "pl-filters")
	require.Contains(t, page, "pl-date")
	require.NotContains(t, page, "pl-zoom")
	require.Contains(t, page, "data-embedded=\"false\"")
	require.NotContains(t, page, "‹ Автоматизации")
	month := get("/automations/planner/data?date=2026-12-21&view=month")
	require.Contains(t, month, `"note_days":["2026-11-30","2026-12-21","2027-01-03"]`)
	require.Empty(t, core.ensuredNote)
	require.Contains(t, get("/day?date=21-Dec-2026"), "/calendar?date=2026-12-21")
}
