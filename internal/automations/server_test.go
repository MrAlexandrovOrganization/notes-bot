package automations

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"notes-bot/core"
	"notes-bot/internal/automationevents"
	"notes-bot/internal/taskidentity"
	"notes-bot/notifications"
	pb "notes-bot/proto/automation/v1"
	notes "notes-bot/proto/notes"
	notifpb "notes-bot/proto/notifications"
)

type lostAckEvents struct {
	pb.CoreEventsServiceClient
	fail bool
}

func TestCoreAutomationIntegration(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "Templates"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Templates", "Daily.md"), []byte("---\ndate: test\n---\n---\n"), 0644))
	t.Setenv("NOTES_DIR", dir)
	// Core caches its configuration for the life of the process.
	t.Run("recovers after a lost acknowledgement", func(t *testing.T) {
		testCoreToAutomationRecoveryOverGRPC(t, dir)
	})
	t.Run("runs once per reminder task", testReminderRuleRunsOncePerOccurrence)
	t.Run("chains generated tasks by their scheduled day", testAutomationTaskChain)
}

func testAutomationTaskChain(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	const owner = 101
	const inputDate = "11-Jan-2001"
	root := core.NewDefaultNotesServerWithTaskEvents()
	outbox := &core.TaskEventsServer{Enabled: true}
	queue := store.TaskQueue()
	server := &Server{Store: store, Owner: owner}

	// Fix the logical day boundary at the start of this hour so the suite
	// remains deterministic across midnight.
	now := time.Now().UTC()
	store.Day.StartHour = now.Hour()
	createdDate := store.Day.Date(now)
	weekday := pb.TaskWeekday((int(now.Weekday())+6)%7 + 1)

	_, err := root.EnsureNote(ctx, &notes.DateRequest{Date: inputDate})
	require.NoError(t, err)
	_, err = root.AddTask(ctx, &notes.AddTaskRequest{Date: inputDate, TaskText: "Pay"})
	require.NoError(t, err)
	input, err := root.TrackTask(ctx, &notes.TrackTaskRequest{Date: inputDate, ExpectedText: "Pay"})
	require.NoError(t, err)
	parent := taskRule(input.Task.Id, 0, true)
	parent.GetTaskStatus().Date = inputDate
	parent.Action = nil
	parent.CreateTask = &pb.CreateTaskAction{Text: "Save receipt"}
	require.NoError(t, store.Create(ctx, owner, uuid.NewString(), parent))
	foreignParent := taskRule(uuid.NewString(), 0, false)
	foreignParent.CreateTask = &pb.CreateTaskAction{Text: "Save receipt"}
	require.NoError(t, store.Create(ctx, owner+1, uuid.NewString(), foreignParent))
	notifyOnly := taskRule(uuid.NewString(), 0, false)
	require.NoError(t, store.Create(ctx, owner, uuid.NewString(), notifyOnly))

	createNext := func(parentID int64, occurrence *pb.TaskOccurrence, output string) (*pb.CreateRuleResponse, error) {
		rule := &pb.Rule{Trigger: &pb.Rule_AutomationTaskStatus{AutomationTaskStatus: &pb.AutomationTaskTrigger{
			RuleId: parentID, TargetStatus: pb.TaskStatus_TASK_STATUS_COMPLETED, Occurrence: occurrence,
		}}}
		if output != "" {
			rule.CreateTask = &pb.CreateTaskAction{Text: output}
		} else {
			rule.Action = &pb.Rule_Notify{Notify: &pb.NotifyAction{Text: "Done"}}
		}
		return server.CreateRule(ctx, &pb.CreateRuleRequest{UserId: owner, RequestId: uuid.NewString(), Rule: rule})
	}
	_, err = createNext(foreignParent.Id, nil, "")
	require.Equal(t, codes.NotFound, status.Code(err))
	_, err = createNext(notifyOnly.Id, nil, "")
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	child, err := createNext(parent.Id, &pb.TaskOccurrence{Day: &pb.TaskOccurrence_Weekday{Weekday: weekday}}, "File receipt")
	require.NoError(t, err)
	require.Equal(t, "Save receipt", child.Rule.TaskTitle)
	exact := func(day time.Time) *pb.TaskOccurrence {
		return &pb.TaskOccurrence{Day: &pb.TaskOccurrence_Date{Date: day.Format(time.DateOnly)}}
	}
	grandchild, err := createNext(child.Rule.Id, exact(now), "")
	require.NoError(t, err)
	_, err = createNext(parent.Id, exact(now.AddDate(0, 0, 1)), "")
	require.NoError(t, err)

	change := func(date, id string, target notes.TaskStatus) {
		t.Helper()
		_, err := root.SetTaskStatus(ctx, &notes.SetTaskStatusRequest{Date: date, TaskIndex: -1, TaskId: id, Status: target})
		require.NoError(t, err)
		pending, err := outbox.ReadEvents(ctx, &pb.ReadEventsRequest{})
		require.NoError(t, err)
		require.Len(t, pending.Events, 1)
		event := pending.Events[0]
		require.NoError(t, store.Ingest(ctx, event, time.Now()))
		require.NoError(t, store.Ingest(ctx, event, time.Now()))
		_, err = outbox.AckEvent(ctx, &pb.AckEventRequest{Event: event})
		require.NoError(t, err)
	}
	deliver := func(producerID int64) string {
		t.Helper()
		job, err := queue.ClaimTask(ctx, owner)
		require.NoError(t, err)
		require.NotNil(t, job)
		require.Equal(t, producerID, job.AutomationRuleID)
		require.Equal(t, createdDate, job.Date)
		request := &notes.AddTaskOnceRequest{
			Date: job.Date, TaskText: job.Text, OperationId: "task-action:automation:" + job.OperationKey,
			AutomationRuleId: job.AutomationRuleID,
		}
		for range 2 {
			_, err = root.AddAutomationTaskOnce(ctx, request)
			require.NoError(t, err)
		}
		require.NoError(t, queue.CompleteTask(ctx, owner, job.ID, job.LeaseToken, true))
		return automationevents.AutomationTaskID(request.OperationId)
	}
	completed := notes.TaskStatus_TASK_STATUS_COMPLETED
	pending := notes.TaskStatus_TASK_STATUS_PENDING
	for occurrence := 0; occurrence < 2; occurrence++ {
		if occurrence != 0 {
			change(inputDate, input.Task.Id, pending)
		}
		change(inputDate, input.Task.Id, completed)
		first := deliver(parent.Id)
		change(createdDate, first, completed)
		second := deliver(child.Rule.Id)
		change(createdDate, second, completed)
		change(createdDate, first, pending)
		change(createdDate, first, completed)
	}
	tasks, err := root.GetTasks(ctx, &notes.DateRequest{Date: createdDate})
	require.NoError(t, err)
	require.Len(t, tasks.Tasks, 4)
	runs, err := store.Executions(ctx, owner)
	require.NoError(t, err)
	var producers []int64
	for _, run := range runs {
		producers = append(producers, run.RuleId)
	}
	require.ElementsMatch(t, []int64{parent.Id, parent.Id, child.Rule.Id, child.Rule.Id, grandchild.Rule.Id, grandchild.Rule.Id}, producers)
}

func testReminderRuleRunsOncePerOccurrence(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	require.NoError(t, notifications.MigrateReminderSchedules(ctx, store.Pool))
	const owner = 101
	const title = "Same title"
	when := time.Now().UTC().Truncate(24 * time.Hour).Add(36 * time.Hour)
	source, err := notifications.CreateReminder(ctx, store.Pool, owner, title, "daily", nil, when, true)
	require.NoError(t, err)
	other, err := notifications.CreateReminder(ctx, store.Pool, owner, title, "daily", nil, when, true)
	require.NoError(t, err)
	withoutTask, err := notifications.CreateReminder(ctx, store.Pool, owner, title, "daily", nil, when, false)
	require.NoError(t, err)
	withoutAccess, err := notifications.CreateReminder(ctx, store.Pool, owner+1, title, "daily", nil, when, true)
	require.NoError(t, err)

	reminderServer := notifications.NewNotificationsServer(store.Pool, &notifications.Config{})
	server := &Server{Store: store, Owner: owner, Reminders: reminderServer}
	forecast, err := reminderServer.ListPlannedReminderTasks(ctx, &notifpb.ListPlannedReminderTasksRequest{
		UserId: owner, Date: when.UTC().Format("02-Jan-2006"),
	})
	require.NoError(t, err)
	var forecastIDs []int64
	for _, task := range forecast.Tasks {
		forecastIDs = append(forecastIDs, task.ReminderId)
	}
	require.ElementsMatch(t, []int64{source.ID, other.ID}, forecastIDs)
	rule := &pb.Rule{
		Trigger: &pb.Rule_ReminderTaskStatus{ReminderTaskStatus: &pb.ReminderTaskTrigger{
			ReminderId: source.ID, TargetStatus: pb.TaskStatus_TASK_STATUS_COMPLETED,
		}},
		Action:     &pb.Rule_Notify{Notify: &pb.NotifyAction{Text: "Synthetic notification"}},
		CreateTask: &pb.CreateTaskAction{Text: "Synthetic follow-up"},
	}
	create := func(reminderID int64) (*pb.CreateRuleResponse, error) {
		rule.GetReminderTaskStatus().ReminderId = reminderID
		return server.CreateRule(ctx, &pb.CreateRuleRequest{UserId: owner, RequestId: uuid.NewString(), Rule: rule})
	}
	_, err = create(withoutAccess.ID)
	require.Equal(t, codes.NotFound, status.Code(err))
	_, err = create(withoutTask.ID)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	created, err := create(source.ID)
	require.NoError(t, err)
	require.True(t, created.Rule.Armed)
	require.Equal(t, title, created.Rule.TaskTitle)

	coreServer := core.NewDefaultNotesServerWithTaskEvents()
	outbox := &core.TaskEventsServer{Enabled: true}
	const date = "30-Nov-2026"
	createTask := func(reminderID int64, key string) string {
		request := &notes.AddTaskOnceRequest{Date: date, TaskText: title, OperationId: key, ReminderId: reminderID}
		_, err := coreServer.AddReminderTaskOnce(ctx, request)
		require.NoError(t, err)
		_, err = coreServer.AddReminderTaskOnce(ctx, request)
		require.NoError(t, err)
		return automationevents.ReminderTaskID(key)
	}
	first := createTask(source.ID, "reminder:first")
	second := createTask(source.ID, "reminder:second")
	unrelated := createTask(other.ID, "reminder:other")
	_, err = coreServer.AddTask(ctx, &notes.AddTaskRequest{Date: date, TaskText: title})
	require.NoError(t, err)
	tasks, err := coreServer.GetTasks(ctx, &notes.DateRequest{Date: date})
	require.NoError(t, err)
	require.Len(t, tasks.Tasks, 4)
	change := func(id string, index int32, target notes.TaskStatus) {
		_, err := coreServer.SetTaskStatus(ctx, &notes.SetTaskStatusRequest{
			Date: date, TaskIndex: index, TaskId: id, Status: target,
		})
		require.NoError(t, err)
		pending, err := outbox.ReadEvents(ctx, &pb.ReadEventsRequest{})
		require.NoError(t, err)
		require.Len(t, pending.Events, 1)
		event := pending.Events[0]
		require.NoError(t, store.Ingest(ctx, event, time.Now()))
		require.NoError(t, store.Ingest(ctx, event, time.Now()))
		_, err = outbox.AckEvent(ctx, &pb.AckEventRequest{Event: event})
		require.NoError(t, err)
	}
	completed := notes.TaskStatus_TASK_STATUS_COMPLETED
	change(first, -1, completed)
	change(first, -1, notes.TaskStatus_TASK_STATUS_PENDING)
	change(first, -1, completed)
	change(unrelated, -1, completed)
	change("", 3, completed)
	change(second, -1, completed)

	rules, err := server.ListRules(ctx, &pb.ListRulesRequest{UserId: owner})
	require.NoError(t, err)
	require.Len(t, rules.Rules, 1)
	require.True(t, rules.Rules[0].Armed)
	executions, err := server.ListExecutions(ctx, &pb.ListExecutionsRequest{UserId: owner})
	require.NoError(t, err)
	var actions []string
	for _, execution := range executions.Executions {
		actions = append(actions, execution.ActionType)
	}
	require.ElementsMatch(t, []string{"notify", "create_task", "notify", "create_task"}, actions)
}

func (c *lostAckEvents) AckEvent(ctx context.Context, r *pb.AckEventRequest, opts ...grpc.CallOption) (*pb.AckEventResponse, error) {
	if c.fail {
		c.fail = false
		return nil, status.Error(codes.Unavailable, "synthetic lost ack")
	}
	return c.CoreEventsServiceClient.AckEvent(ctx, r, opts...)
}
func testCoreToAutomationRecoveryOverGRPC(t *testing.T, dir string) {
	store := testStore(t)
	ctx := t.Context()
	listener := bufconn.Listen(1 << 20)
	g := grpc.NewServer()
	notes.RegisterNotesServiceServer(g, core.NewDefaultNotesServerWithTaskEvents())
	pb.RegisterCoreEventsServiceServer(g, &core.TaskEventsServer{Enabled: true})
	go g.Serve(listener)
	t.Cleanup(g.Stop)
	conn, err := grpc.NewClient("passthrough:///core-automation-test", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	require.NoError(t, err)
	defer conn.Close()
	client := notes.NewNotesServiceClient(conn)
	source := &lostAckEvents{CoreEventsServiceClient: pb.NewCoreEventsServiceClient(conn), fail: true}
	server := &Server{Store: store, Owner: 101, Core: client, Events: source}
	_, err = client.EnsureNote(ctx, &notes.DateRequest{Date: "12-Nov-2026"})
	require.NoError(t, err)
	_, err = client.AddTask(ctx, &notes.AddTaskRequest{Date: "12-Nov-2026", TaskText: "Complete this task"})
	require.NoError(t, err)
	tracked, err := client.TrackTask(ctx, &notes.TrackTaskRequest{Date: "12-Nov-2026", TaskIndex: 0, ExpectedText: "Complete this task"})
	require.NoError(t, err)
	rule := taskRule(tracked.Task.Id, 0, false)
	created, err := server.CreateRule(ctx, &pb.CreateRuleRequest{UserId: 101, RequestId: uuid.NewString(), Rule: rule})
	require.NoError(t, err)
	require.True(t, created.Rule.Armed)
	// All existing Notes clients call this same backwards-compatible mutation RPC.
	_, err = client.SetTaskStatus(ctx, &notes.SetTaskStatusRequest{Date: "12-Nov-2026", TaskIndex: 0, Status: notes.TaskStatus_TASK_STATUS_COMPLETED})
	require.NoError(t, err)
	note, err := client.GetNote(ctx, &notes.DateRequest{Date: "12-Nov-2026"})
	require.NoError(t, err)
	require.NotContains(t, note.Content, taskidentity.TaskMarkerPrefix)
	raw, err := os.ReadFile(filepath.Join(dir, "Daily", "12-Nov-2026.md"))
	require.NoError(t, err)
	require.Contains(t, string(raw), taskidentity.TaskMarkerPrefix)
	require.Error(t, server.Poll(ctx)) // database commit succeeded; source acknowledgement was lost
	executions, err := store.Executions(ctx, 101)
	require.NoError(t, err)
	require.Len(t, executions, 1)
	restarted := &Server{Store: store, Owner: 101, Core: client, Events: source}
	require.NoError(t, restarted.Poll(ctx))
	pending, err := source.ReadEvents(ctx, &pb.ReadEventsRequest{})
	require.NoError(t, err)
	require.Empty(t, pending.Events)
	executions, err = store.Executions(ctx, 101)
	require.NoError(t, err)
	require.Len(t, executions, 1)
	claimed, err := restarted.ClaimDelivery(ctx, &pb.ClaimDeliveryRequest{UserId: 101})
	require.NoError(t, err)
	require.NotNil(t, claimed.Delivery)
	_, err = restarted.CompleteDelivery(ctx, &pb.CompleteDeliveryRequest{UserId: 101, DeliveryId: claimed.Delivery.Id, LeaseToken: claimed.Delivery.LeaseToken, Success: true})
	require.NoError(t, err)
	executions, err = store.Executions(ctx, 101)
	require.NoError(t, err)
	require.Equal(t, "sent", executions[0].Status)
	_, err = restarted.ListRules(ctx, &pb.ListRulesRequest{UserId: 202})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
}
func TestRuleValidation(t *testing.T) {
	for _, r := range []*pb.Rule{nil, {}, taskRule("bad-id", 0, false), taskRule(uuid.NewString(), -1, false), taskRule(uuid.NewString(), 2592001, false)} {
		require.Error(t, validateRule(r))
	}
	r := taskRule(uuid.NewString(), 1800, true)
	require.NoError(t, validateRule(r))
}
