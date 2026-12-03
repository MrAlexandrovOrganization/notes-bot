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
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	"notes-bot/frontends/telegram/clients"
	"notes-bot/frontends/web/views"
	pb "notes-bot/proto/automation/v1"
)

type webWorkflowClient struct {
	pb.WorkflowsServiceClient
	workflow  *pb.Workflow
	workflows []*pb.Workflow
	save      *pb.SaveWorkflowRequest
	saveErr   error
	deleted   *pb.DeleteWorkflowRequest
}

func (c *webWorkflowClient) ListWorkflows(_ context.Context, _ *pb.ListWorkflowsRequest, _ ...grpc.CallOption) (*pb.ListWorkflowsResponse, error) {
	if c.workflows != nil {
		return &pb.ListWorkflowsResponse{Workflows: c.workflows}, nil
	}
	return &pb.ListWorkflowsResponse{Workflows: []*pb.Workflow{c.workflow}}, nil
}

func (*webWorkflowClient) ListWorkflowRuns(_ context.Context, _ *pb.ListWorkflowRunsRequest, _ ...grpc.CallOption) (*pb.ListWorkflowRunsResponse, error) {
	return &pb.ListWorkflowRunsResponse{Runs: []*pb.WorkflowRun{{WorkflowName: "Проверить покупки", Status: "completed"}}}, nil
}

func (*webWorkflowClient) ListWorkflowPlaces(_ context.Context, _ *pb.ListWorkflowPlacesRequest, _ ...grpc.CallOption) (*pb.ListWorkflowPlacesResponse, error) {
	return &pb.ListWorkflowPlacesResponse{Places: []*pb.WorkflowPlace{{Id: uuid.NewString(), Name: "Магазин"}}}, nil
}

func (c *webWorkflowClient) SaveWorkflow(_ context.Context, req *pb.SaveWorkflowRequest, _ ...grpc.CallOption) (*pb.Workflow, error) {
	c.save = req
	return req.Workflow, c.saveErr
}

func (c *webWorkflowClient) DeleteWorkflow(_ context.Context, req *pb.DeleteWorkflowRequest, _ ...grpc.CallOption) (*emptypb.Empty, error) {
	c.deleted = req
	return &emptypb.Empty{}, nil
}

func TestWebWorkflowEditorKeepsDraftAndRestrictsTaskLookup(t *testing.T) {
	a := testApp(t)
	a.Cfg.RootID = 101
	base := newFakeCore()
	base.todayDate = "02-Dec-2026"
	task := &clients.Task{ID: uuid.NewString(), Text: "Купить продукты", Index: 3}
	base.tasks[base.todayDate] = []*clients.Task{{Text: task.Text, Index: task.Index}}
	a.Core = &webAutomationCore{fakeCore: base, task: task}
	client := &webWorkflowClient{workflow: &pb.Workflow{Id: 7, Revision: 2, Name: "<Список покупок>", Enabled: true}}
	a.Workflows, a.Automations = client, &webAutomationClient{}
	router := a.NewRouter()
	request := func(method, path string, form url.Values, origin string, authenticated bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if authenticated {
			r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: a.signSession(newSessionID(), time.Now().Add(time.Hour))})
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}

	page := request(http.MethodGet, "/automations", nil, "", true)
	require.Equal(t, http.StatusOK, page.Code)
	require.Contains(t, page.Body.String(), "&lt;Список покупок&gt;")
	require.Contains(t, page.Body.String(), "Выполнено")
	require.Contains(t, page.Body.String(), "/automations?legacy=1")
	_, tabs, found := strings.Cut(page.Body.String(), `<nav class="notes-tabs"`)
	require.True(t, found)
	tabs, _, found = strings.Cut(tabs, "</nav>")
	require.True(t, found)
	for _, tab := range []string{`href="/day"`, `href="/english"`, `href="/reminders"`, `href="/automations" class="notes-tab" aria-current="page"`} {
		_, tabs, found = strings.Cut(tabs, tab)
		require.True(t, found, "missing or out-of-order tab %s", tab)
	}
	lookupURL := "/automations/workflows/tasks?date=2026-12-02"
	require.Equal(t, http.StatusSeeOther, request(http.MethodGet, lookupURL, nil, "", false).Code)
	tasks := request(http.MethodGet, lookupURL, nil, "", true)
	require.Equal(t, http.StatusOK, tasks.Code)
	require.JSONEq(t, `{"date":"02-Dec-2026","tasks":[{"index":3,"text":"Купить продукты"}]}`, tasks.Body.String())
	editor := request(http.MethodGet, "/automations/workflows/new", nil, "", true)
	require.Equal(t, http.StatusOK, editor.Code)
	require.Contains(t, editor.Body.String(), "Магазин")

	draft := `{"name":"Проверка <магазина>","enabled":true,"trigger":{"taskStatus":{"date":"02-Dec-2026","targetStatus":2}},"steps":[{"id":"` + uuid.NewString() + `","waitSeconds":600}]}`
	form := url.Values{"workflow": {draft}, "request_id": {uuid.NewString()}, "task_index": {"3"}, "task_text": {task.Text}}
	saveURL := "/automations/workflows"
	require.Equal(t, http.StatusForbidden, request(http.MethodPost, saveURL, form, "https://elsewhere.test", true).Code)
	require.Nil(t, client.save)
	client.saveErr = status.Error(codes.InvalidArgument, "task condition references a step that is not always executed earlier")
	rejected := request(http.MethodPost, saveURL, form, "", true)
	require.Equal(t, http.StatusBadRequest, rejected.Code)
	require.Contains(t, rejected.Body.String(), views.WorkflowDependencyError)
	require.Contains(t, rejected.Body.String(), "Проверка &lt;магазина&gt;")
	require.EqualValues(t, 101, client.save.GetUserId())
	require.Equal(t, task.ID, client.save.GetWorkflow().GetTrigger().GetTaskStatus().GetTaskId())
	require.EqualValues(t, 600, client.save.GetWorkflow().GetSteps()[0].GetWaitSeconds())
	client.saveErr = nil
	require.Equal(t, http.StatusSeeOther, request(http.MethodPost, saveURL, form, "", true).Code)

	toggle := url.Values{"revision": {"2"}, "enabled": {"false"}}
	require.Equal(t, http.StatusSeeOther, request(http.MethodPost, "/automations/workflows/7/toggle", toggle, "", true).Code)
	require.False(t, client.save.GetWorkflow().GetEnabled())
	deleted := request(http.MethodPost, "/automations/workflows/7/delete", url.Values{"revision": {"2"}}, "", true)
	require.Equal(t, http.StatusSeeOther, deleted.Code)
	require.EqualValues(t, 101, client.deleted.GetUserId())
	require.EqualValues(t, 7, client.deleted.GetId())
}

func TestWebWorkflowEditorOffersFutureTaskSourcesAndKeepsDraft(t *testing.T) {
	a := testApp(t)
	a.Cfg.RootID = 101
	a.Cfg.TimezoneOffsetHours = 3
	taskStep, reminderStep := uuid.NewString(), uuid.NewString()
	const sourceID int64 = 9007199254740993
	client := &webWorkflowClient{workflows: []*pb.Workflow{
		{Id: 7, Revision: 1, Name: "Текущий", Steps: []*pb.WorkflowStep{
			{Id: uuid.NewString(), Kind: &pb.WorkflowStep_CreateTask{CreateTask: "Исключённый самоссылочный шаг"}},
		}},
		{Id: sourceID, Revision: 1, Name: "Источник <задач>", Steps: []*pb.WorkflowStep{
			{Id: taskStep, Kind: &pb.WorkflowStep_CreateTask{CreateTask: "Прочитать книгу"}},
			{Id: uuid.NewString(), Kind: &pb.WorkflowStep_Branch{Branch: &pb.WorkflowBranch{
				ThenSteps: []*pb.WorkflowStep{
					{Id: reminderStep, Kind: &pb.WorkflowStep_CreateReminder{CreateReminder: &pb.WorkflowReminder{Title: "Прочитать книгу", CreateTask: true}}},
				},
				ElseSteps: []*pb.WorkflowStep{
					{Id: uuid.NewString(), Kind: &pb.WorkflowStep_CreateReminder{CreateReminder: &pb.WorkflowReminder{Title: "Только уведомление из сценария"}}},
				},
			}}},
		}},
	}}
	a.Workflows = client
	a.Notifications = &fakeNotifications{reminders: []*clients.ReminderInfo{
		{ID: sourceID, Title: "Книга по расписанию", NextFireAt: time.Date(2026, 12, 3, 6, 30, 0, 0, time.UTC), IsActive: true, CreateTask: true},
		{ID: 8, Title: "Только уведомление", IsActive: true},
		{ID: 9, Title: "Неактивное уведомление", CreateTask: true},
	}}
	router := a.NewRouter()
	cookie := &http.Cookie{Name: sessionCookieName, Value: a.signSession(newSessionID(), time.Now().Add(time.Hour))}
	request := func(method, path string, fields url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(fields.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	page := request(http.MethodGet, "/automations/workflows/7", nil)
	require.Equal(t, http.StatusOK, page.Code)
	_, sources, found := strings.Cut(page.Body.String(), "<template data-reminder-source-options>")
	require.True(t, found)
	require.Contains(t, sources, `value="9007199254740993"`)
	require.Contains(t, sources, "Книга по расписанию · 03.12.2026 09:30")
	require.Contains(t, sources, `label="Источник &lt;задач&gt;" data-workflow-id="9007199254740993"`)
	require.Contains(t, sources, `value="`+taskStep+`">Шаг 1 · Прочитать книгу`)
	require.Contains(t, sources, `value="`+reminderStep+`">Шаг 2.да.1 · Из уведомления «Прочитать книгу»`)
	require.NotContains(t, sources, `data-workflow-id="7"`)
	require.NotContains(t, sources, "Только уведомление")
	require.NotContains(t, sources, "Неактивное уведомление")

	const endpoint = "/automations/workflows"
	fields := url.Values{
		"request_id": {uuid.NewString()},
		"workflow":   {`{"name":"Следующий сценарий","enabled":true,"trigger":{"reminderTaskStatus":{"reminderId":"9007199254740993","targetStatus":2,"occurrence":{"weekday":3}}},"steps":[{"id":"` + uuid.NewString() + `","waitSeconds":600}]}`},
	}
	require.Equal(t, http.StatusSeeOther, request(http.MethodPost, endpoint, fields).Code)
	scheduled := client.save.GetWorkflow().GetTrigger().GetReminderTaskStatus()
	require.Equal(t, sourceID, scheduled.GetReminderId())
	require.Equal(t, pb.TaskWeekday_TASK_WEEKDAY_WEDNESDAY, scheduled.GetOccurrence().GetWeekday())
	fields.Set("workflow", `{"name":"Следующий сценарий","enabled":true,"trigger":{"workflowTaskStatus":{"workflowId":"9007199254740993","stepId":"`+reminderStep+`","targetStatus":2}},"steps":[{"id":"`+uuid.NewString()+`","waitSeconds":600}]}`)
	client.saveErr = status.Error(codes.InvalidArgument, "workflow task trigger creates a cycle")
	cycle := request(http.MethodPost, endpoint, fields)
	require.Equal(t, http.StatusBadRequest, cycle.Code)
	require.Contains(t, cycle.Body.String(), views.WorkflowTriggerCycle)
	require.Contains(t, cycle.Body.String(), "Следующий сценарий")
	selected := client.save.GetWorkflow().GetTrigger().GetWorkflowTaskStatus()
	require.Equal(t, sourceID, selected.GetWorkflowId())
	require.Equal(t, reminderStep, selected.GetStepId())
}

func TestWebWorkflowConditionTaskOptionsIncludePendingReminderTasks(t *testing.T) {
	a := testApp(t)
	a.Cfg.RootID = 101
	a.Cfg.TimezoneOffsetHours = 3
	a.Workflows = &webWorkflowClient{}
	base := newFakeCore()
	const date = "03-Dec-2026"
	realTaskID, producedTaskID := uuid.NewString(), uuid.NewString()
	base.tasks[date] = []*clients.Task{
		{Index: 0, ID: realTaskID, Text: "Уже создана", ReminderID: 42, GeneratedTaskDate: date},
		{Index: 1, ID: uuid.NewString(), Text: "С другого дня", ReminderID: 43, GeneratedTaskDate: "02-Dec-2026"},
		{Index: 2, ID: producedTaskID, Text: "Создана раньше"},
	}
	a.Core = base
	fireAt := time.Date(2026, 12, 3, 6, 30, 0, 0, time.UTC)
	reminders := &webPlannedReminders{byDay: map[string][]clients.PlannedReminderTask{date: {
		{ReminderID: 42, Title: "Уже создана", FireAt: fireAt, TaskID: uuid.NewString()},
		{ReminderID: 43, Title: "Проверить список", FireAt: fireAt, TaskID: uuid.NewString()},
		{ReminderID: 44, Title: "Создана раньше", FireAt: fireAt, TaskID: producedTaskID},
		{ReminderID: 9007199254740993, Title: "В пути", FireAt: fireAt, TaskID: uuid.NewString()},
	}}}
	a.Notifications = reminders
	router := a.NewRouter()
	cookie := &http.Cookie{Name: sessionCookieName, Value: a.signSession(newSessionID(), time.Now().Add(time.Hour))}
	const url = "/automations/workflows/tasks?date=2026-12-03"
	request := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	trigger := request(url)
	require.Equal(t, http.StatusOK, trigger.Code)
	require.NotContains(t, trigger.Body.String(), `"planned"`)
	require.Empty(t, reminders.lastDay)

	condition := request(url + "&include=planned")
	require.Equal(t, http.StatusOK, condition.Code)
	require.Equal(t, date, reminders.lastDay)
	require.EqualValues(t, 101, reminders.lastUser)
	var options workflowTaskOptions
	require.NoError(t, json.Unmarshal(condition.Body.Bytes(), &options))
	require.Equal(t, realTaskID, options.Tasks[0].ID)
	require.Equal(t, []workflowPlannedTaskOption{
		{ReminderID: "43", Title: "Проверить список", FireTime: "03.12.2026 09:30"},
		{ReminderID: "9007199254740993", Title: "В пути", FireTime: "03.12.2026 09:30"},
	}, options.Planned)
}

func TestWebWorkflowConditionTracksTaskWithSameOriginAndStaleCheck(t *testing.T) {
	a := testApp(t)
	a.Workflows = &webWorkflowClient{}
	task := &clients.Task{ID: uuid.NewString(), Text: "Купить продукты", Index: 3}
	core := &webConditionTaskTracker{task: task}
	a.Core = core
	router := a.NewRouter()
	cookie := &http.Cookie{Name: sessionCookieName, Value: a.signSession(newSessionID(), time.Now().Add(time.Hour))}
	request := func(origin string, authenticated bool, expected string) *httptest.ResponseRecorder {
		t.Helper()
		fields := url.Values{"date": {"2026-12-03"}, "index": {"3"}, "expected": {expected}}
		r := httptest.NewRequest(http.MethodPost, "/automations/workflows/tasks/track", strings.NewReader(fields.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		if authenticated {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	require.Equal(t, http.StatusSeeOther, request("http://example.com", false, task.Text).Code)
	require.Equal(t, http.StatusForbidden, request("https://elsewhere.test", true, task.Text).Code)
	require.Equal(t, 0, core.calls)
	require.Equal(t, http.StatusConflict, request("http://example.com", true, "Старая задача").Code)
	tracked := request("http://example.com", true, task.Text)
	require.Equal(t, http.StatusOK, tracked.Code)
	require.JSONEq(t, `{"date":"03-Dec-2026","id":"`+task.ID+`","text":"Купить продукты"}`, tracked.Body.String())
	require.Equal(t, 2, core.calls)
}

type webConditionTaskTracker struct {
	clients.CoreService
	task  *clients.Task
	calls int
}

func (c *webConditionTaskTracker) TrackTask(_ context.Context, date string, index int, expected string) (*clients.Task, error) {
	c.calls++
	if date != "03-Dec-2026" || index != c.task.Index || expected != c.task.Text {
		return nil, status.Error(codes.FailedPrecondition, "task changed")
	}
	return c.task, nil
}
