package tghandlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/mymmrac/telego"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"notes-bot/frontends/telegram/clients"
	"notes-bot/frontends/telegram/config"
	"notes-bot/frontends/telegram/resources"
	"notes-bot/frontends/telegram/tgstates"
	pb "notes-bot/proto/automation/v1"
)

type automationCore struct {
	clients.CoreService
	task        *clients.Task
	tasksByDate map[string][]*clients.Task
	dates       []string
}

func (c *automationCore) GetTasks(_ context.Context, date string) ([]*clients.Task, error) {
	c.dates = append(c.dates, date)
	if c.tasksByDate != nil {
		return c.tasksByDate[date], nil
	}
	return []*clients.Task{c.task}, nil
}
func (c *automationCore) TrackTask(_ context.Context, _ string, index int, expected string) (*clients.Task, error) {
	if index != c.task.Index || expected != c.task.Text {
		panic("stale task selection")
	}
	return c.task, nil
}

type automationClient struct {
	pb.AutomationsServiceClient
	rule      *pb.Rule
	rules     []*pb.Rule
	saves     int
	delivery  *pb.Delivery
	completed *pb.CompleteDeliveryRequest
}

func (c *automationClient) ListRules(context.Context, *pb.ListRulesRequest, ...grpc.CallOption) (*pb.ListRulesResponse, error) {
	return &pb.ListRulesResponse{Rules: c.rules}, nil
}
func (c *automationClient) CreateRule(_ context.Context, r *pb.CreateRuleRequest, _ ...grpc.CallOption) (*pb.CreateRuleResponse, error) {
	if _, err := uuid.Parse(r.RequestId); err != nil {
		panic("request identity missing")
	}
	c.saves++
	c.rule = proto.Clone(r.Rule).(*pb.Rule)
	return &pb.CreateRuleResponse{Rule: c.rule}, nil
}
func (c *automationClient) ClaimDelivery(context.Context, *pb.ClaimDeliveryRequest, ...grpc.CallOption) (*pb.ClaimDeliveryResponse, error) {
	return &pb.ClaimDeliveryResponse{Delivery: c.delivery}, nil
}
func (c *automationClient) CompleteDelivery(_ context.Context, r *pb.CompleteDeliveryRequest, _ ...grpc.CallOption) (*pb.CompleteDeliveryResponse, error) {
	c.completed = r
	return &pb.CompleteDeliveryResponse{}, nil
}
func TestAutomationWizardPersistsTaskIdentityAndDelay(t *testing.T) {
	ctx := t.Context()
	state := &noteFlowState{value: tgstates.UserContext{ActiveDate: "12-Nov-2026"}}
	client := &automationClient{}
	core := &automationCore{task: &clients.Task{ID: uuid.NewString(), Text: "<Task> & report", Index: 2}}
	transport := &noteFlowHTTP{}
	b, err := telego.NewBot("123:"+strings.Repeat("a", 35), telego.WithHTTPClient(&http.Client{Transport: transport}), telego.WithDiscardLogger())
	require.NoError(t, err)
	app := &App{Cfg: &config.Config{RootID: 101}, Core: core, Automations: client, State: state, Logger: zap.NewNop()}
	q := &telego.CallbackQuery{Message: &telego.Message{MessageID: 1, Chat: telego.Chat{ID: 101}}}
	action := func(parts ...string) {
		t.Helper()
		require.NoError(t, app.handleAutomationAction(ctx, b, q, 101, append([]string{"automation"}, parts...)))
	}
	text := func(value string) {
		t.Helper()
		uc, err := state.GetContext(ctx, 101)
		require.NoError(t, err)
		automationStateText(app, ctx, b, nil, 101, 101, value, uc)
	}
	action("new")
	action("task", "2")
	action("status", "2")
	action("action", "both")
	text("<Notify> & check")
	text("Create a follow-up task")
	text("NaN")
	require.Equal(t, tgstates.StateAutomationDelay, state.value.State)
	text("30")
	action("repeat", "once")
	require.Contains(t, transport.forms[len(transport.forms)-1].Get("text"), "&lt;Task&gt; &amp; report")
	raw, err := json.Marshal(state.value)
	require.NoError(t, err)
	var restored tgstates.UserContext
	require.NoError(t, json.Unmarshal(raw, &restored))
	state.value = restored
	action("save")
	require.Equal(t, 1, client.saves)
	require.Equal(t, int32(1800), client.rule.DelaySeconds)
	require.Equal(t, "<Notify> & check", client.rule.GetNotify().GetText())
	require.Equal(t, "Create a follow-up task", client.rule.GetCreateTask().GetText())
	require.Equal(t, core.task.ID, client.rule.GetTaskStatus().TaskId)
	action("save")
	require.Equal(t, 1, client.saves)
}

type automationReminders struct {
	clients.NotificationsService
	reminder *clients.ReminderInfo
}

type automationForecast struct {
	clients.NotificationsService
	byDate map[string][]clients.PlannedReminderTask
	dates  []string
	err    error
}

func (n *automationForecast) ListPlannedReminderTasks(_ context.Context, _ int64, date string) ([]clients.PlannedReminderTask, error) {
	n.dates = append(n.dates, date)
	return n.byDate[date], n.err
}

func TestAutomationSourcesCalendarFiltersForecastAndSavesExactDay(t *testing.T) {
	ctx := t.Context()
	const active = "12-Nov-2026"
	const future = "09-Dec-2026"
	state := &noteFlowState{value: tgstates.UserContext{ActiveDate: active}}
	client := &automationClient{}
	createdID := uuid.NewString()
	core := &automationCore{tasksByDate: map[string][]*clients.Task{
		active: {{ID: uuid.NewString(), Text: "Task on active day", Index: 0}},
		future: {{ID: createdID, Text: "Already created", Index: 0}},
	}}
	fire := time.Date(2026, 12, 9, 23, 30, 0, 0, time.UTC)
	forecast := &automationForecast{byDate: map[string][]clients.PlannedReminderTask{
		future: {
			{ReminderID: 41, TaskID: createdID, Title: "Already created", FireAt: fire},
			{ReminderID: 42, TaskID: uuid.NewString(), Title: "<Tomorrow> & weekday", FireAt: fire},
		},
	}}
	transport := &noteFlowHTTP{}
	b, err := telego.NewBot("123:"+strings.Repeat("a", 35), telego.WithHTTPClient(&http.Client{Transport: transport}), telego.WithDiscardLogger())
	require.NoError(t, err)
	app := &App{Cfg: &config.Config{RootID: 101, TimezoneOffsetHours: 3, DayStartHour: 7}, Core: core, Automations: client, Notifications: forecast, State: state, Logger: zap.NewNop()}
	q := &telego.CallbackQuery{Message: &telego.Message{MessageID: 1, Chat: telego.Chat{ID: 101}}}
	action := func(parts ...string) {
		t.Helper()
		require.NoError(t, app.handleAutomationAction(ctx, b, q, 101, append([]string{"automation"}, parts...)))
	}
	text := func(value string) {
		t.Helper()
		uc, err := state.GetContext(ctx, 101)
		require.NoError(t, err)
		automationStateText(app, ctx, b, nil, 101, 101, value, uc)
	}
	action("new")
	require.Equal(t, active, state.value.AutomationDraft.Date)
	markup := transport.forms[len(transport.forms)-1].Get("reply_markup")
	require.Contains(t, markup, "Task on active day")
	require.Contains(t, markup, "automation:list:0")
	require.Contains(t, markup, "automation:history")
	action("calendar")
	require.Equal(t, tgstates.StateAutomationSourceCalendar, state.value.State)
	require.Contains(t, transport.forms[len(transport.forms)-1].Get("reply_markup"), "automation:calendar:2026-12")
	action("calendar", "2026-12")
	require.Contains(t, transport.forms[len(transport.forms)-1].Get("reply_markup"), "automation:day:"+future)
	action("day", future)
	require.Equal(t, []string{active, future}, core.dates)
	require.Equal(t, core.dates, forecast.dates)
	require.Equal(t, active, state.value.ActiveDate)
	require.Equal(t, future, state.value.AutomationDraft.Date)
	markup = transport.forms[len(transport.forms)-1].Get("reply_markup")
	require.Contains(t, markup, "📋 Already created")
	require.Contains(t, markup, "🕒 10.12 02:30")
	require.Contains(t, markup, "automation:planned:42:"+future)
	require.NotContains(t, markup, "automation:planned:41:")
	action("planned", "42", active)
	require.Equal(t, tgstates.StateAutomationTask, state.value.State)
	action("planned", "42", future)
	require.Equal(t, tgstates.StateAutomationOccurrence, state.value.State)
	require.Contains(t, transport.forms[len(transport.forms)-1].Get("reply_markup"), "Только 09.12.2026")
	require.Contains(t, transport.forms[len(transport.forms)-1].Get("text"), "&lt;Tomorrow&gt; &amp; weekday")
	action("occurrence", "selected")
	action("status", "2")
	action("action", "notify")
	text("Send follow-up")
	text("0")
	action("save")
	require.Equal(t, 1, client.saves)
	trigger := client.rule.GetReminderTaskStatus()
	require.EqualValues(t, 42, trigger.GetReminderId())
	require.Equal(t, "2026-12-09", trigger.GetOccurrence().GetDate())
	require.Equal(t, "Send follow-up", client.rule.GetNotify().GetText())
	require.False(t, client.rule.Repeat)
}

func TestAutomationForecastErrorKeepsExistingTasks(t *testing.T) {
	state := &noteFlowState{value: tgstates.UserContext{ActiveDate: "12-Nov-2026"}}
	core := &automationCore{task: &clients.Task{ID: uuid.NewString(), Text: "Existing task", Index: 2}}
	forecast := &automationForecast{err: errors.New("forecast temporarily unavailable")}
	transport := &noteFlowHTTP{}
	b, err := telego.NewBot("123:"+strings.Repeat("a", 35), telego.WithHTTPClient(&http.Client{Transport: transport}), telego.WithDiscardLogger())
	require.NoError(t, err)
	app := &App{Core: core, Automations: &automationClient{}, Notifications: forecast, State: state, Logger: zap.NewNop()}
	q := &telego.CallbackQuery{Message: &telego.Message{MessageID: 1, Chat: telego.Chat{ID: 101}}}
	action := func(parts ...string) {
		t.Helper()
		require.NoError(t, app.handleAutomationAction(t.Context(), b, q, 101, append([]string{"automation"}, parts...)))
	}
	action("new")
	form := transport.forms[len(transport.forms)-1]
	require.Contains(t, form.Get("text"), resources.AutomationForecastUnavailable)
	require.Contains(t, form.Get("reply_markup"), "automation:task:2:12-Nov-2026")
	action("task", "2", "12-Nov-2026")
	require.Equal(t, tgstates.StateAutomationStatus, state.value.State)
	require.Equal(t, core.task.ID, state.value.AutomationDraft.TaskID)
}

func (n *automationReminders) GetReminder(_ context.Context, id, user int64) (*clients.ReminderInfo, error) {
	if n.reminder.ID == id && n.reminder.UserID == user {
		return n.reminder, nil
	}
	return nil, nil
}

func TestReminderAutomationWizardSkipsTaskLookupAndFrequency(t *testing.T) {
	ctx := t.Context()
	state := &noteFlowState{}
	client := &automationClient{}
	notifications := &automationReminders{reminder: &clients.ReminderInfo{
		ID: 42, UserID: 101, Title: "<Pay> & file", CreateTask: true,
	}}
	transport := &noteFlowHTTP{}
	b, err := telego.NewBot("123:"+strings.Repeat("a", 35), telego.WithHTTPClient(&http.Client{Transport: transport}), telego.WithDiscardLogger())
	require.NoError(t, err)
	app := &App{Automations: client, Notifications: notifications, State: state, Logger: zap.NewNop()}
	q := &telego.CallbackQuery{Message: &telego.Message{MessageID: 1, Chat: telego.Chat{ID: 101}}}
	action := func(parts ...string) {
		t.Helper()
		require.NoError(t, app.handleAutomationAction(ctx, b, q, 101, append([]string{"automation"}, parts...)))
	}
	text := func(value string) {
		t.Helper()
		uc, err := state.GetContext(ctx, 101)
		require.NoError(t, err)
		automationStateText(app, ctx, b, nil, 101, 101, value, uc)
	}
	action("reminder", "42")
	require.Equal(t, tgstates.StateAutomationOccurrence, state.value.State)
	require.Contains(t, transport.forms[len(transport.forms)-1].Get("text"), "&lt;Pay&gt; &amp; file")
	action("occurrence", "any")
	require.Equal(t, tgstates.StateAutomationStatus, state.value.State)
	action("status", "2")
	action("action", "notify")
	text("Send a receipt")
	raw, err := json.Marshal(state.value)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "occurrence_date")
	require.NotContains(t, string(raw), "occurrence_weekday")
	state.value = tgstates.UserContext{}
	require.NoError(t, json.Unmarshal(raw, &state.value))
	text("5")
	require.Equal(t, tgstates.StateAutomationConfirm, state.value.State)
	confirm := transport.forms[len(transport.forms)-1]
	require.Contains(t, confirm.Get("text"), resources.AutomationOncePerTask)
	require.Contains(t, confirm.Get("reply_markup"), "automation:save")

	action("save")
	require.Equal(t, 1, client.saves)
	require.EqualValues(t, 42, client.rule.GetReminderTaskStatus().GetReminderId())
	require.Equal(t, pb.TaskStatus_TASK_STATUS_COMPLETED, client.rule.GetReminderTaskStatus().GetTargetStatus())
	require.Nil(t, client.rule.GetReminderTaskStatus().GetOccurrence())
	require.EqualValues(t, 300, client.rule.DelaySeconds)
	require.Equal(t, "Send a receipt", client.rule.GetNotify().GetText())
	require.False(t, client.rule.Repeat)
	require.Nil(t, client.rule.GetTaskStatus())
}

func TestAutomationNextStepSelectsTaskOccurrenceAndPreservesItInDraft(t *testing.T) {
	cases := []struct {
		name       string
		choice     string
		label      string
		occurrence *pb.TaskOccurrence
	}{
		{
			name: "exact date", choice: "date", label: "02.12.2026",
			occurrence: &pb.TaskOccurrence{Day: &pb.TaskOccurrence_Date{Date: "2026-12-02"}},
		},
		{
			name: "weekday", choice: "7", label: "Воскресенье",
			occurrence: &pb.TaskOccurrence{Day: &pb.TaskOccurrence_Weekday{Weekday: pb.TaskWeekday_TASK_WEEKDAY_SUNDAY}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			state := &noteFlowState{}
			baseTrigger := &pb.Rule_ReminderTaskStatus{ReminderTaskStatus: &pb.ReminderTaskTrigger{
				ReminderId: 13, TargetStatus: pb.TaskStatus_TASK_STATUS_COMPLETED,
				Occurrence: &pb.TaskOccurrence{Day: &pb.TaskOccurrence_Weekday{Weekday: pb.TaskWeekday_TASK_WEEKDAY_MONDAY}},
			}}
			client := &automationClient{rules: []*pb.Rule{
				{Id: 42, TaskTitle: "Reminder", Trigger: baseTrigger, CreateTask: &pb.CreateTaskAction{Text: "<Follow-up> & check"}},
				{Id: 43, TaskTitle: "Reminder", Trigger: baseTrigger},
			}}
			transport := &noteFlowHTTP{}
			bot, err := telego.NewBot("123:"+strings.Repeat("a", 35), telego.WithHTTPClient(&http.Client{Transport: transport}), telego.WithDiscardLogger())
			require.NoError(t, err)
			app := &App{Automations: client, State: state, Logger: zap.NewNop()}
			query := &telego.CallbackQuery{Message: &telego.Message{MessageID: 1, Chat: telego.Chat{ID: 101}}}
			action := func(parts ...string) {
				t.Helper()
				require.NoError(t, app.handleAutomationAction(ctx, bot, query, 101, append([]string{"automation"}, parts...)))
			}
			text := func(value string) {
				t.Helper()
				uc, err := state.GetContext(ctx, 101)
				require.NoError(t, err)
				automationStateText(app, ctx, bot, nil, 101, 101, value, uc)
			}
			action("list", "0")
			require.Contains(t, transport.forms[len(transport.forms)-1].Get("reply_markup"), "Понедельник · Reminder")
			action("view", "43")
			require.NotContains(t, transport.forms[len(transport.forms)-1].Get("reply_markup"), resources.AutomationNextStep)
			action("parent", "43")
			require.Contains(t, transport.forms[len(transport.forms)-1].Get("text"), resources.AutomationParentMissing)
			action("view", "42")
			view := transport.forms[len(transport.forms)-1]
			require.Contains(t, view.Get("text"), "Понедельник")
			require.Contains(t, view.Get("reply_markup"), resources.AutomationNextStep)
			require.Contains(t, view.Get("reply_markup"), "automation:parent:42")
			action("parent", "42")
			require.Equal(t, tgstates.StateAutomationOccurrence, state.value.State)
			require.Contains(t, transport.forms[len(transport.forms)-1].Get("text"), "&lt;Follow-up&gt; &amp; check")
			action("occurrence", tc.choice)
			if tc.choice == "date" {
				require.Equal(t, tgstates.StateAutomationOccurrenceDate, state.value.State)
				text("2026-02-31")
				require.Equal(t, tgstates.StateAutomationOccurrenceDate, state.value.State)
				text(tc.occurrence.GetDate())
			}
			require.Equal(t, tgstates.StateAutomationStatus, state.value.State)
			action("status", "3")
			action("action", "task")
			text("Another task")
			text("0")
			require.Equal(t, tgstates.StateAutomationConfirm, state.value.State)
			confirmation := transport.forms[len(transport.forms)-1].Get("text")
			require.Contains(t, confirmation, tc.label)
			require.Contains(t, confirmation, resources.AutomationOncePerTask)
			raw, err := json.Marshal(state.value)
			require.NoError(t, err)
			state.value = tgstates.UserContext{}
			require.NoError(t, json.Unmarshal(raw, &state.value))
			action("save")
			require.Equal(t, 1, client.saves)
			trigger := client.rule.GetAutomationTaskStatus()
			require.EqualValues(t, 42, trigger.GetRuleId())
			require.Equal(t, pb.TaskStatus_TASK_STATUS_REJECTED, trigger.GetTargetStatus())
			require.True(t, proto.Equal(tc.occurrence, trigger.GetOccurrence()))
			require.Equal(t, "Another task", client.rule.GetCreateTask().GetText())
			require.False(t, client.rule.Repeat)
		})
	}
}

func TestAutomationDeliveryUsesSharedLeasePolicy(t *testing.T) {
	for _, expired := range []bool{false, true} {
		t.Run(strconv.FormatBool(expired), func(t *testing.T) {
			expiry := time.Now().Add(time.Minute)
			if expired {
				expiry = time.Now().Add(-time.Second)
			}
			client := &automationClient{delivery: &pb.Delivery{Id: 1, LeaseToken: uuid.NewString(), Text: "<Notify> & task", ExpiresAt: timestamppb.New(expiry)}}
			transport := &noteFlowHTTP{}
			b, err := telego.NewBot("123:"+strings.Repeat("a", 35), telego.WithHTTPClient(&http.Client{Transport: transport}), telego.WithDiscardLogger())
			require.NoError(t, err)
			app := &App{Cfg: &config.Config{RootID: 101}, Automations: client, Logger: zap.NewNop()}
			found, err := app.deliverAutomation(t.Context(), b)
			require.True(t, found)
			require.Equal(t, !expired, client.completed.Success)
			if expired {
				require.ErrorIs(t, err, context.DeadlineExceeded)
				require.Empty(t, transport.forms)
			} else {
				require.NoError(t, err)
				require.Len(t, transport.forms, 1)
				require.Contains(t, transport.forms[0].Get("text"), "&lt;Notify&gt; &amp; task")
			}
		})
	}
}
