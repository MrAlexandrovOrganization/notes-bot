package webapp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"notes-bot/frontends/telegram/clients"
	"notes-bot/frontends/telegram/resources"
	pb "notes-bot/proto/automation/v1"
)

type webAutomationCore struct {
	*fakeCore
	tracked bool
	task    *clients.Task
}

func (c *webAutomationCore) TrackTask(_ context.Context, _ string, index int, expected string) (*clients.Task, error) {
	if index != c.task.Index || expected != c.task.Text {
		panic("unexpected tracked task")
	}
	c.tracked = true
	return c.task, nil
}

type webAutomationClient struct {
	pb.AutomationsServiceClient
	created *pb.CreateRuleRequest
	rules   []*pb.Rule
}

func (c *webAutomationClient) ListRules(context.Context, *pb.ListRulesRequest, ...grpc.CallOption) (*pb.ListRulesResponse, error) {
	return &pb.ListRulesResponse{Rules: c.rules}, nil
}
func (c *webAutomationClient) ListExecutions(context.Context, *pb.ListExecutionsRequest, ...grpc.CallOption) (*pb.ListExecutionsResponse, error) {
	return &pb.ListExecutionsResponse{}, nil
}
func (c *webAutomationClient) CreateRule(_ context.Context, r *pb.CreateRuleRequest, _ ...grpc.CallOption) (*pb.CreateRuleResponse, error) {
	c.created = r
	return &pb.CreateRuleResponse{Rule: r.Rule}, nil
}
func TestWebAutomationFormAndOwnerScope(t *testing.T) {
	a := testApp(t)
	a.Cfg.RootID = 101
	base := newFakeCore()
	task := &clients.Task{ID: uuid.NewString(), Index: 0, Text: "<script> & task"}
	base.tasks["12-Nov-2026"] = []*clients.Task{task}
	a.Core = &webAutomationCore{fakeCore: base, task: task}
	auto := &webAutomationClient{}
	a.Automations = auto
	router := a.NewRouter()
	request := func(method, path string, form url.Values, authenticated bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if authenticated {
			r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: a.signSession(newSessionID(), time.Now().Add(time.Hour))})
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	require.Equal(t, http.StatusSeeOther, request("GET", "/automations?date=12-Nov-2026", nil, false).Code)
	page := request("GET", "/automations?date=12-Nov-2026", nil, true)
	require.Equal(t, http.StatusOK, page.Code)
	require.Contains(t, page.Body.String(), "&lt;script&gt;")
	require.NotContains(t, page.Body.String(), "<script> & task")
	tracked := request("POST", "/automations/track", url.Values{"date": {"12-Nov-2026"}, "index": {"0"}, "expected": {task.Text}}, true)
	require.Equal(t, http.StatusSeeOther, tracked.Code)
	require.True(t, a.Core.(*webAutomationCore).tracked)
	form := url.Values{"date": {"12-Nov-2026"}, "task_id": {task.ID}, "request_id": {uuid.NewString()}, "status": {"2"}, "text": {"Check report"}, "task_text": {"File report"}, "minutes": {"30"}}
	saved := request("POST", "/automations", form, true)
	require.Equal(t, http.StatusSeeOther, saved.Code)
	require.EqualValues(t, 101, auto.created.UserId)
	require.EqualValues(t, 1800, auto.created.Rule.DelaySeconds)
	require.Equal(t, "Check report", auto.created.Rule.GetNotify().GetText())
	require.Equal(t, "File report", auto.created.Rule.GetCreateTask().GetText())
	form.Set("minutes", "-1")
	require.Equal(t, http.StatusBadRequest, request("POST", "/automations", form, true).Code)
}

func TestWebLegacyReminderLinkConfiguresAutomationBeforeTaskExists(t *testing.T) {
	a := testApp(t)
	a.Cfg.RootID = 101
	a.Notifications = &fakeNotifications{reminders: []*clients.ReminderInfo{
		{ID: 42, Title: "<Pay> & file", CreateTask: true},
		{ID: 43, Title: "Read message"},
	}}
	auto := &webAutomationClient{}
	a.Automations = auto
	router := a.NewRouter()
	cookie := &http.Cookie{Name: sessionCookieName, Value: a.signSession(newSessionID(), time.Now().Add(time.Hour))}
	request := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	const setupPath = "/automations?reminder=42"
	card := request(http.MethodGet, "/reminders", nil)
	require.Equal(t, http.StatusOK, card.Code)
	require.NotContains(t, card.Body.String(), "/automations?reminder=")

	page := request(http.MethodGet, setupPath, nil)
	require.Equal(t, http.StatusOK, page.Code)
	require.Contains(t, page.Body.String(), "&lt;Pay&gt; &amp; file")
	require.Contains(t, page.Body.String(), `name="reminder_id" value="42"`)
	require.Contains(t, page.Body.String(), resources.AutomationOncePerTask)
	require.Contains(t, page.Body.String(), `name="occurrence"`)
	require.NotContains(t, page.Body.String(), `name="repeat"`)
	require.Equal(t, http.StatusNotFound, request(http.MethodGet, "/automations?reminder=43", nil).Code)
	require.Equal(t, http.StatusNotFound, request(http.MethodGet, "/automations?reminder=44", nil).Code)

	form := url.Values{
		"reminder_id": {"42"}, "request_id": {uuid.NewString()}, "status": {"3"},
		"task_text": {"Follow up"}, "minutes": {"10"}, "repeat": {"yes"}, "occurrence": {"7"},
	}
	saved := request(http.MethodPost, "/automations", form)
	require.Equal(t, http.StatusSeeOther, saved.Code)
	require.EqualValues(t, 101, auto.created.UserId)
	rule := auto.created.Rule
	require.EqualValues(t, 42, rule.GetReminderTaskStatus().GetReminderId())
	require.Equal(t, pb.TaskStatus_TASK_STATUS_REJECTED, rule.GetReminderTaskStatus().GetTargetStatus())
	require.EqualValues(t, 7, rule.GetReminderTaskStatus().GetOccurrence().GetWeekday())
	require.EqualValues(t, 600, rule.DelaySeconds)
	require.Equal(t, "Follow up", rule.GetCreateTask().GetText())
	require.False(t, rule.Repeat)
	require.Nil(t, rule.GetTaskStatus())

	rule.Armed = true
	rule.TaskTitle = "<Pay> & file"
	auto.rules = []*pb.Rule{rule}
	list := request(http.MethodGet, setupPath, nil)
	require.Equal(t, http.StatusOK, list.Code)
	require.Contains(t, list.Body.String(), " — отклонена")
	require.Contains(t, list.Body.String(), resources.AutomationOccurrenceLabel(rule.GetReminderTaskStatus().GetOccurrence()))
}

type webPlannedReminders struct {
	*fakeNotifications
	byDay    map[string][]clients.PlannedReminderTask
	lastUser int64
	lastDay  string
	err      error
}

func (n *webPlannedReminders) ListPlannedReminderTasks(_ context.Context, user int64, date string) ([]clients.PlannedReminderTask, error) {
	n.lastUser, n.lastDay = user, date
	return n.byDay[date], n.err
}

func TestWebAutomationSourcesByDate(t *testing.T) {
	a := testApp(t)
	a.Cfg.RootID = 101
	a.Cfg.TimezoneOffsetHours = 3
	core := newFakeCore()
	core.todayDate = "04-Dec-2026"
	alreadyCreated := &clients.Task{ID: uuid.NewString(), Text: "Already created"}
	core.tasks["06-Dec-2026"] = []*clients.Task{alreadyCreated}
	a.Core = core
	fireAt := time.Date(2026, 12, 6, 6, 0, 0, 0, time.UTC)
	reminders := &webPlannedReminders{
		fakeNotifications: &fakeNotifications{reminders: []*clients.ReminderInfo{
			{ID: 42, Title: "<Pay> & file", CreateTask: true},
		}},
		byDay: map[string][]clients.PlannedReminderTask{
			"06-Dec-2026": {
				{ReminderID: 42, TaskID: uuid.NewString(), Title: "<Pay> & file", FireAt: fireAt},
				{ReminderID: 43, TaskID: alreadyCreated.ID, Title: "Already materialized forecast", FireAt: fireAt},
			},
		},
	}
	a.Notifications = reminders
	auto := &webAutomationClient{}
	a.Automations = auto
	router := a.NewRouter()
	cookie := &http.Cookie{Name: sessionCookieName, Value: a.signSession(newSessionID(), time.Now().Add(time.Hour))}
	request := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	today := request(http.MethodGet, "/automations", nil)
	require.Equal(t, http.StatusOK, today.Code)
	require.Equal(t, "04-Dec-2026", reminders.lastDay)
	require.Contains(t, today.Body.String(), `type="date" name="date" value="2026-12-04"`)
	require.Contains(t, today.Body.String(), resources.AutomationNoSources)
	require.Equal(t, http.StatusBadRequest, request(http.MethodGet, "/automations?date=2026-02-29", nil).Code)

	for _, day := range []string{"2026-12-06", "06-Dec-2026"} {
		response := request(http.MethodGet, "/automations?date="+day, nil)
		require.Equal(t, http.StatusOK, response.Code)
		body := response.Body.String()
		require.Equal(t, "06-Dec-2026", reminders.lastDay)
		require.EqualValues(t, 101, reminders.lastUser)
		require.Contains(t, body, `type="date" name="date" value="2026-12-06"`)
		require.Contains(t, body, resources.AutomationExistingTasks)
		require.Contains(t, body, "Already created")
		require.Contains(t, body, `name="date" value="06-Dec-2026"`)
		require.Contains(t, body, resources.AutomationPlannedTasks)
		require.Contains(t, body, "&lt;Pay&gt; &amp; file")
		require.Contains(t, body, "06.12.2026 09:00")
		require.Contains(t, body, "/automations?date=2026-12-06&amp;reminder=42#automation-setup")
		require.NotContains(t, body, "Already materialized forecast")
		require.Less(t, strings.Index(body, resources.AutomationExistingTasks), strings.Index(body, resources.AutomationList))
	}
	reminders.err = errors.New("forecast temporarily unavailable")
	fallback := request(http.MethodGet, "/automations?date=2026-12-06", nil)
	require.Equal(t, http.StatusOK, fallback.Code)
	require.Contains(t, fallback.Body.String(), "Already created")
	require.Contains(t, fallback.Body.String(), resources.AutomationForecastUnavailable)

	setup := request(http.MethodGet, "/automations?date=2026-12-06&reminder=42", nil)
	require.Equal(t, http.StatusOK, setup.Code)
	require.Contains(t, setup.Body.String(), `name="reminder_id" value="42"`)
	require.Contains(t, setup.Body.String(), `<option value="date" selected`)
	require.Contains(t, setup.Body.String(), `name="occurrence_date" value="2026-12-06"`)
	require.Contains(t, setup.Body.String(), `<option value="any">`)
	require.Contains(t, setup.Body.String(), `<option value="7">`)

	form := url.Values{
		"reminder_id": {"42"}, "request_id": {uuid.NewString()}, "status": {"2"}, "minutes": {"0"},
		"text": {"Notify me"}, "occurrence": {"date"}, "occurrence_date": {"2026-12-06"},
	}
	require.Equal(t, http.StatusSeeOther, request(http.MethodPost, "/automations", form).Code)
	require.Equal(t, "2026-12-06", auto.created.Rule.GetReminderTaskStatus().GetOccurrence().GetDate())
	form.Set("request_id", uuid.NewString())
	form.Set("occurrence", "any")
	form.Del("occurrence_date")
	require.Equal(t, http.StatusSeeOther, request(http.MethodPost, "/automations", form).Code)
	require.Nil(t, auto.created.Rule.GetReminderTaskStatus().GetOccurrence())
}

func TestWebAutomationCardConfiguresNextStepForGeneratedTask(t *testing.T) {
	a := testApp(t)
	a.Cfg.RootID = 101
	a.Core = newFakeCore()
	auto := &webAutomationClient{rules: []*pb.Rule{
		{Id: 51, TaskTitle: "Original task", CreateTask: &pb.CreateTaskAction{Text: "<Check> & file"}},
		{Id: 52, TaskTitle: "Other task", Action: &pb.Rule_Notify{Notify: &pb.NotifyAction{Text: "Send update"}}},
	}}
	a.Automations = auto
	router := a.NewRouter()
	cookie := &http.Cookie{Name: sessionCookieName, Value: a.signSession(newSessionID(), time.Now().Add(time.Hour))}
	request := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	const setupPath = "/automations?source_rule=51"
	cards := request(http.MethodGet, "/automations?date=30-Nov-2026", nil)
	require.Equal(t, http.StatusOK, cards.Code)
	require.Contains(t, cards.Body.String(), setupPath+"#automation-setup")
	require.Contains(t, cards.Body.String(), resources.AutomationNextStep)
	require.NotContains(t, cards.Body.String(), "/automations?source_rule=52")

	a.Core = nil
	page := request(http.MethodGet, setupPath, nil)
	require.Equal(t, http.StatusOK, page.Code)
	require.Contains(t, page.Body.String(), "&lt;Check&gt; &amp; file")
	require.Contains(t, page.Body.String(), `name="source_rule_id" value="51"`)
	require.Contains(t, page.Body.String(), `type="date" name="occurrence_date"`)
	require.Contains(t, page.Body.String(), resources.AutomationOccurrenceAny)
	require.Contains(t, page.Body.String(), resources.AutomationOncePerTask)
	require.NotContains(t, page.Body.String(), `name="repeat"`)
	require.Equal(t, http.StatusNotFound, request(http.MethodGet, "/automations?source_rule=52", nil).Code)
	require.Equal(t, http.StatusNotFound, request(http.MethodGet, "/automations?source_rule=53", nil).Code)
	require.Equal(t, http.StatusBadRequest, request(http.MethodGet, setupPath+"&reminder=50", nil).Code)

	form := url.Values{
		"source_rule_id": {"51"}, "request_id": {uuid.NewString()}, "status": {"2"}, "minutes": {"4"},
		"text": {"Send confirmation"}, "repeat": {"yes"}, "occurrence": {"date"}, "occurrence_date": {"2028-02-29"},
	}
	saved := request(http.MethodPost, "/automations", form)
	require.Equal(t, http.StatusSeeOther, saved.Code)
	require.EqualValues(t, 101, auto.created.UserId)
	rule := auto.created.Rule
	trigger := rule.GetAutomationTaskStatus()
	require.EqualValues(t, 51, trigger.GetRuleId())
	require.Equal(t, pb.TaskStatus_TASK_STATUS_COMPLETED, trigger.GetTargetStatus())
	require.Equal(t, "2028-02-29", trigger.GetOccurrence().GetDate())
	require.EqualValues(t, 240, rule.GetDelaySeconds())
	require.Equal(t, "Send confirmation", rule.GetNotify().GetText())
	require.False(t, rule.GetRepeat())
	require.Nil(t, rule.GetTaskStatus())

	rule.Armed = true
	rule.TaskTitle = "<Check> & file"
	auto.rules = append(auto.rules, rule)
	list := request(http.MethodGet, setupPath, nil)
	require.Equal(t, http.StatusOK, list.Code)
	require.Contains(t, list.Body.String(), resources.AutomationOccurrenceLabel(trigger.GetOccurrence()))

	form.Set("occurrence_date", "2028-02-30")
	require.Equal(t, http.StatusBadRequest, request(http.MethodPost, "/automations", form).Code)
	form.Del("occurrence_date")
	form.Set("occurrence", "8")
	require.Equal(t, http.StatusBadRequest, request(http.MethodPost, "/automations", form).Code)
	form.Set("occurrence", "any")
	form.Set("reminder_id", "50")
	require.Equal(t, http.StatusBadRequest, request(http.MethodPost, "/automations", form).Code)
	form.Del("reminder_id")
	form.Set("request_id", uuid.NewString())
	require.Equal(t, http.StatusSeeOther, request(http.MethodPost, "/automations", form).Code)
	require.Nil(t, auto.created.Rule.GetAutomationTaskStatus().GetOccurrence())
}
