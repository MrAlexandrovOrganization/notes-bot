package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"

	"notes-bot/core"
	"notes-bot/internal/automations"
	"notes-bot/internal/taskactions"
	"notes-bot/internal/taskidentity"
	"notes-bot/notifications"
	automationpb "notes-bot/proto/automation/v1"
	locationpb "notes-bot/proto/location/v1"
	notespb "notes-bot/proto/notes"
	notifpb "notes-bot/proto/notifications"
)

type workflowTaskList struct {
	notespb.NotesServiceClient
	tasks []*notespb.Task
	date  string
}

func (l *workflowTaskList) GetTasks(_ context.Context, req *notespb.DateRequest, _ ...grpc.CallOption) (*notespb.TasksResponse, error) {
	if req.GetDate() != l.date || !req.GetFailOnReadError() {
		return nil, status.Error(codes.InvalidArgument, "unexpected date request")
	}
	return &notespb.TasksResponse{Tasks: l.tasks}, nil
}

func TestWorkflowTaskReferencesUseStableIdentity(t *testing.T) {
	const date = "03-Dec-2026"
	source := &workflowTaskList{date: date, tasks: []*notespb.Task{
		{Id: "d7ddcddc-0f38-47c6-9ec7-a259bcbd2048", Text: "Отчёт"},
		{Id: "9af7549a-a979-4d59-9dbb-eea65a4660f2", Text: "Отчёт", State: notespb.TaskState_TASK_STATE_COMPLETED},
		{ReminderId: 7, GeneratedTaskDate: "02-Dec-2026", Text: "Перенесённая задача"},
	}}
	adapter := workflowTasks{core: source}
	ctx := t.Context()
	const selected = "9af7549a-a979-4d59-9dbb-eea65a4660f2"
	current, err := adapter.TaskStatus(ctx, date, selected, "")
	require.NoError(t, err)
	require.Equal(t, automationpb.TaskStatus_TASK_STATUS_COMPLETED, current)
	source.tasks[1].Text = "Отчёт по покупкам"
	source.tasks[0], source.tasks[1] = source.tasks[1], source.tasks[0]
	current, err = adapter.TaskStatus(ctx, date, selected, "")
	require.NoError(t, err)
	require.Equal(t, automationpb.TaskStatus_TASK_STATUS_COMPLETED, current)

	current, err = adapter.ReminderTaskStatus(ctx, date, 7)
	require.NoError(t, err)
	require.Equal(t, automationpb.TaskStatus_TASK_STATUS_UNSPECIFIED, current)
	source.tasks = append(source.tasks, &notespb.Task{ReminderId: 7, GeneratedTaskDate: date, Text: "Текущая задача"})
	current, err = adapter.ReminderTaskStatus(ctx, date, 7)
	require.NoError(t, err)
	require.Equal(t, automationpb.TaskStatus_TASK_STATUS_PENDING, current)
	source.tasks = append(source.tasks, &notespb.Task{ReminderId: 7, Text: "Старая задача без даты"})
	_, err = adapter.ReminderTaskStatus(ctx, date, 7)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
}

func TestWorkflowTaskAndReminderIntegration(t *testing.T) {
	// Core loads its vault configuration once. All isolated DB scenarios use this vault.
	dsn := os.Getenv("TEST_AUTOMATIONS_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_AUTOMATIONS_DATABASE_URL to a disposable loopback PostgreSQL")
	}
	client := workflowTestCore(t)
	t.Run("calendar task", func(t *testing.T) {
		ctx := t.Context()
		pool := workflowTestPool(t)
		require.NoError(t, notifications.MigrateReminderSchedules(ctx, pool))
		service := notifications.NewNotificationsServer(pool, &notifications.Config{CalendarOwner: 42})
		start := time.Date(2031, 3, 7, 23, 30, 0, 0, time.UTC)
		event, err := service.SaveCalendarEvent(ctx, &notifpb.SaveCalendarEventRequest{UserId: 42, CreateTask: true, Event: &notifpb.CalendarEvent{
			Id: uuid.NewString(), Title: "Прогулка", StartUnix: start.Unix(), EndUnix: start.Add(time.Hour).Unix(), TzOffset: 3, ReminderMinutes: 15,
		}})
		require.NoError(t, err)
		require.Equal(t, "08-Mar-2031", event.TaskDate)
		workerCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			taskactions.Run(workerCtx, client, service.CalendarTaskQueue(), "calendar", 42, func() {})
		}()
		defer func() { cancel(); <-done }()
		require.Eventually(t, func() bool {
			tasks, err := client.GetTasks(ctx, &notespb.DateRequest{Date: event.TaskDate})
			return err == nil && len(tasks.Tasks) == 1 && tasks.Tasks[0].Id == event.TaskId && tasks.Tasks[0].Text == event.Title
		}, 8*time.Second, 100*time.Millisecond)
	})
	t.Run("ordinary writes", func(t *testing.T) { testWorkflowCreatesOrdinaryTaskAndReminder(t, client) })
	t.Run("generated task sources", func(t *testing.T) { testWorkflowUsesScheduledAndWorkflowTaskOutputs(t, client) })
}

func testWorkflowCreatesOrdinaryTaskAndReminder(t *testing.T, client *workflowTestCoreClient) {
	pool := workflowTestPool(t)
	ctx := t.Context()
	const owner = 42
	store := &automations.Store{Pool: pool}
	require.NoError(t, store.Migrate(ctx))
	require.NoError(t, notifications.MigrateReminderSchedules(ctx, pool))
	reminders := notifications.NewNotificationsServer(pool, &notifications.Config{})
	placeID := uuid.NewString()
	location := &workflowTestLocation{placeID: placeID}
	server := &automations.WorkflowServer{
		Store: store, Owner: owner, Location: location, Tasks: workflowTasks{client}, Reminders: workflowReminders{reminders},
	}
	day := store.Day.Date(time.Now())
	const scheduledReminder = 19
	before, err := server.Tasks.ReminderTaskStatus(ctx, day, scheduledReminder)
	require.NoError(t, err)
	require.Equal(t, automationpb.TaskStatus_TASK_STATUS_UNSPECIFIED, before)
	_, err = client.AddReminderTaskOnce(ctx, &notespb.AddTaskOnceRequest{
		Date: day, TaskText: "Купить продукты", OperationId: uuid.NewString(), ReminderId: scheduledReminder,
	})
	require.NoError(t, err)
	pending := automationpb.TaskStatus_TASK_STATUS_PENDING
	createdStepID := uuid.NewString()
	condition := func(task *automationpb.WorkflowTaskCondition, then ...*automationpb.WorkflowStep) *automationpb.WorkflowStep {
		return &automationpb.WorkflowStep{Id: uuid.NewString(), Kind: &automationpb.WorkflowStep_Branch{Branch: &automationpb.WorkflowBranch{
			Condition: &automationpb.WorkflowCondition{Kind: &automationpb.WorkflowCondition_Task{Task: task}}, ThenSteps: then,
		}}}
	}
	_, err = server.SaveWorkflow(ctx, &automationpb.SaveWorkflowRequest{
		UserId: owner, RequestId: uuid.NewString(), Workflow: &automationpb.Workflow{
			Name: "Покупки", Enabled: true,
			Trigger: &automationpb.WorkflowTrigger{Kind: &automationpb.WorkflowTrigger_Place{Place: &automationpb.PlaceTrigger{PlaceId: placeID, Transition: "enter"}}},
			Steps: []*automationpb.WorkflowStep{condition(&automationpb.WorkflowTaskCondition{Date: day, ReminderId: scheduledReminder, Status: pending},
				&automationpb.WorkflowStep{Id: createdStepID, Kind: &automationpb.WorkflowStep_CreateTask{CreateTask: "Проверить список покупок"}},
				&automationpb.WorkflowStep{Id: uuid.NewString(), Kind: &automationpb.WorkflowStep_WaitSeconds{WaitSeconds: 1}},
				condition(&automationpb.WorkflowTaskCondition{CreatedByStep: createdStepID, Status: pending},
					&automationpb.WorkflowStep{Id: uuid.NewString(), Kind: &automationpb.WorkflowStep_CreateReminder{CreateReminder: &automationpb.WorkflowReminder{Title: "Проверь список покупок", CreateTask: true}}},
				),
			)},
		},
	})
	require.NoError(t, err)
	require.NoError(t, pool.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&location.eventAt))
	require.NoError(t, server.PollLocation(ctx))
	require.NoError(t, server.PollLocation(ctx))

	runnerCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		server.Run(runnerCtx, func() { t.Error("workflow processing failed") })
	}()
	t.Cleanup(func() { stop(); <-done })
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		runs, err := server.ListWorkflowRuns(ctx, &automationpb.ListWorkflowRunsRequest{UserId: owner})
		require.NoError(c, err)
		require.Len(c, runs.GetRuns(), 1)
		require.Equal(c, "completed", runs.GetRuns()[0].GetStatus())
	}, 15*time.Second, 100*time.Millisecond)
	tasks, err := client.GetTasks(ctx, &notespb.DateRequest{Date: day})
	require.NoError(t, err)
	require.Len(t, tasks.GetTasks(), 2)
	require.Equal(t, "Проверить список покупок", tasks.GetTasks()[1].GetText())
	require.NotEmpty(t, tasks.GetTasks()[1].GetId())
	list, err := reminders.ListReminders(ctx, &notifpb.ListRemindersRequest{UserId: owner})
	require.NoError(t, err)
	require.Len(t, list.GetReminders(), 1)
	require.Equal(t, "Проверь список покупок", list.GetReminders()[0].GetTitle())
	require.True(t, list.GetReminders()[0].GetCreateTask())
}

type workflowTestLocation struct {
	placeID string
	eventAt time.Time
}

func (l *workflowTestLocation) ListPlaces(context.Context, *locationpb.ListPlacesRequest, ...grpc.CallOption) (*locationpb.ListPlacesResponse, error) {
	return &locationpb.ListPlacesResponse{Places: []*locationpb.Place{{Id: l.placeID, Name: "Магазин", Version: 1}}}, nil
}

func (l *workflowTestLocation) ListEvents(_ context.Context, req *locationpb.ListEventsRequest, _ ...grpc.CallOption) (*locationpb.ListEventsResponse, error) {
	if req.GetAfterSequence() != 0 || l.eventAt.IsZero() {
		return &locationpb.ListEventsResponse{NextSequence: req.GetAfterSequence()}, nil
	}
	at := timestamppb.New(l.eventAt)
	return &locationpb.ListEventsResponse{NextSequence: 1, Events: []*locationpb.PlaceEvent{{
		Sequence: 1, PlaceId: l.placeID, PlaceVersion: 1, Transition: "entered", OccurredAt: at, ConfirmedAt: at,
	}}}, nil
}

type workflowTestCoreClient struct {
	notespb.NotesServiceClient
	events automationpb.CoreEventsServiceClient
}

func workflowTestCore(t *testing.T) *workflowTestCoreClient {
	t.Helper()
	vault := t.TempDir()
	t.Setenv("NOTES_DIR", vault)
	t.Setenv("TEMPLATE_SUBDIR", "Templates")
	require.NoError(t, os.Mkdir(filepath.Join(vault, "Templates"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(vault, "Templates", "Daily.md"), []byte("---\ntags:\n  - daily\n---\n---\n\n"), 0600))
	server := grpc.NewServer()
	notespb.RegisterNotesServiceServer(server, core.NewDefaultNotesServerWithTaskEvents())
	automationpb.RegisterCoreEventsServiceServer(server, &core.TaskEventsServer{Enabled: true})
	listener := bufconn.Listen(1 << 20)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///workflow-core-test", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	return &workflowTestCoreClient{
		NotesServiceClient: notespb.NewNotesServiceClient(conn),
		events:             automationpb.NewCoreEventsServiceClient(conn),
	}
}

func testWorkflowUsesScheduledAndWorkflowTaskOutputs(t *testing.T, client *workflowTestCoreClient) {
	ctx := t.Context()
	pool := workflowTestPool(t)
	store := &automations.Store{Pool: pool}
	require.NoError(t, store.Migrate(ctx))
	require.NoError(t, notifications.MigrateReminderSchedules(ctx, pool))
	reminders := notifications.NewNotificationsServer(pool, &notifications.Config{})
	const owner = 42
	server := &automations.WorkflowServer{
		Store: store, Owner: owner, Tasks: workflowTasks{client}, Reminders: workflowReminders{reminders},
		ReminderSources: reminders,
	}
	events := &automations.Server{Store: store, Owner: owner, Events: client.events}
	fireAt := time.Now().UTC().Truncate(time.Microsecond)
	source, err := notifications.CreateReminder(ctx, pool, owner, "Утреннее чтение", "daily", nil, fireAt, true)
	require.NoError(t, err)
	save := func(name string, trigger *automationpb.WorkflowTrigger, steps ...*automationpb.WorkflowStep) *automationpb.Workflow {
		t.Helper()
		out, err := server.SaveWorkflow(ctx, &automationpb.SaveWorkflowRequest{
			UserId: owner, RequestId: uuid.NewString(),
			Workflow: &automationpb.Workflow{Name: name, Trigger: trigger, Steps: steps, Enabled: true},
		})
		require.NoError(t, err)
		return out
	}
	notice := func(title string, createTask bool) *automationpb.WorkflowStep {
		return &automationpb.WorkflowStep{Id: uuid.NewString(), Kind: &automationpb.WorkflowStep_CreateReminder{
			CreateReminder: &automationpb.WorkflowReminder{Title: title, CreateTask: createTask},
		}}
	}
	const book = "Прочитать книгу"
	completed := automationpb.TaskStatus_TASK_STATUS_COMPLETED
	readNotice := notice(book, true)
	direct := &automationpb.WorkflowStep{Id: uuid.NewString(), Kind: &automationpb.WorkflowStep_CreateTask{CreateTask: book}}
	wait := &automationpb.WorkflowStep{Id: uuid.NewString(), Kind: &automationpb.WorkflowStep_WaitSeconds{WaitSeconds: 5}}
	branch := &automationpb.WorkflowStep{Id: uuid.NewString(), Kind: &automationpb.WorkflowStep_Branch{
		Branch: &automationpb.WorkflowBranch{
			Condition: &automationpb.WorkflowCondition{Kind: &automationpb.WorkflowCondition_Task{
				Task: &automationpb.WorkflowTaskCondition{CreatedByStep: readNotice.GetId(), Status: completed},
			}},
			ThenSteps: []*automationpb.WorkflowStep{notice("Молодец", false)},
			ElseSteps: []*automationpb.WorkflowStep{notice("Книга ещё не прочитана", false)},
		},
	}}
	producer := save("Чтение", &automationpb.WorkflowTrigger{Kind: &automationpb.WorkflowTrigger_ReminderTaskStatus{
		ReminderTaskStatus: &automationpb.ReminderTaskTrigger{ReminderId: source.ID, TargetStatus: completed},
	}}, direct, readNotice, wait, branch)
	follow := func(step *automationpb.WorkflowStep, title string) {
		save(title, &automationpb.WorkflowTrigger{Kind: &automationpb.WorkflowTrigger_WorkflowTaskStatus{
			WorkflowTaskStatus: &automationpb.WorkflowTaskTrigger{WorkflowId: producer.GetId(), StepId: step.GetId(), TargetStatus: completed},
		}}, notice(title, false))
	}
	follow(readNotice, "Выполнена задача из уведомления")
	follow(direct, "Выполнена прямая задача")

	// Generate the same stable identity as the ordinary reminder scheduler.
	createTask := func(reminderID int64, title string, at time.Time) string {
		t.Helper()
		operation := taskidentity.ReminderTaskOperationID(reminderID, at)
		result, err := client.AddReminderTaskOnce(ctx, &notespb.AddTaskOnceRequest{
			Date: store.Day.Date(at), TaskText: title, OperationId: operation, ReminderId: reminderID,
		})
		require.NoError(t, err)
		require.True(t, result.GetSuccess())
		return taskidentity.ReminderTaskID(operation)
	}
	complete := func(date, id string) {
		t.Helper()
		result, err := client.SetTaskStatus(ctx, &notespb.SetTaskStatusRequest{
			Date: date, TaskId: id, Status: notespb.TaskStatus_TASK_STATUS_COMPLETED,
		})
		require.NoError(t, err)
		require.True(t, result.GetSuccess())
	}
	day := store.Day.Date(fireAt)
	complete(day, createTask(source.ID, source.Title, fireAt))
	complete(day, createTask(source.ID, source.Title, fireAt.Add(time.Second)))
	require.NoError(t, events.Poll(ctx))

	runnerCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		server.Run(runnerCtx, func() { t.Error("workflow processing failed") })
	}()
	t.Cleanup(func() { stop(); <-done })
	var generated []*notifpb.Reminder
	list := func(c *assert.CollectT) []*notifpb.Reminder {
		result, err := reminders.ListReminders(ctx, &notifpb.ListRemindersRequest{UserId: owner})
		require.NoError(c, err)
		return result.GetReminders()
	}
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		var found []*notifpb.Reminder
		for _, reminder := range list(c) {
			if reminder.GetTitle() == book {
				found = append(found, reminder)
			}
		}
		require.Len(c, found, 2)
		generated = found
	}, 8*time.Second, 50*time.Millisecond)
	for i, reminder := range generated {
		at := reminder.GetNextFireAt().AsTime()
		id := createTask(reminder.GetId(), book, at)
		if i == 0 {
			complete(store.Day.Date(at), id)
		}
	}
	// Identical direct task titles are independent sources from both reminder tasks.
	tasks, err := client.GetTasks(ctx, &notespb.DateRequest{Date: day})
	require.NoError(t, err)
	var directCount int
	for _, task := range tasks.GetTasks() {
		if task.GetText() == book && task.GetReminderId() == 0 {
			complete(day, task.GetId())
			directCount++
		}
	}
	require.Equal(t, 2, directCount)
	require.NoError(t, events.Poll(ctx))
	require.NoError(t, events.Poll(ctx))
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		counts := make(map[string]int)
		for _, reminder := range list(c) {
			counts[reminder.GetTitle()]++
		}
		require.Equal(c, 1, counts["Молодец"])
		require.Equal(c, 1, counts["Книга ещё не прочитана"])
		require.Equal(c, 1, counts["Выполнена задача из уведомления"])
		require.Equal(c, 2, counts["Выполнена прямая задача"])
	}, 12*time.Second, 100*time.Millisecond)
}

func workflowTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_AUTOMATIONS_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_AUTOMATIONS_DATABASE_URL to a disposable loopback PostgreSQL")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	local := func(host string) bool { return host == "localhost" || net.ParseIP(host).IsLoopback() }
	require.True(t, local(cfg.ConnConfig.Host))
	for _, fallback := range cfg.ConnConfig.Fallbacks {
		require.True(t, local(fallback.Host))
	}
	require.Contains(t, []string{"automations_test", "voicejobs_test"}, cfg.ConnConfig.Database)
	admin, err := pgxpool.NewWithConfig(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(admin.Close)
	schema := pgx.Identifier{"workflow_adapters_" + strings.ReplaceAll(uuid.NewString(), "-", "")}.Sanitize()
	_, err = admin.Exec(t.Context(), "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		require.NoError(t, err)
	})
	cfg = cfg.Copy()
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
}
