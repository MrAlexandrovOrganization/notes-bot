package automations

import (
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"notes-bot/internal/automationevents"
	"notes-bot/notifications"
	pb "notes-bot/proto/automation/v1"
	notifpb "notes-bot/proto/notifications"
)

func TestWorkflowTriggersFollowGeneratedTasksOncePerInstance(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	const owner = 42
	require.NoError(t, notifications.MigrateReminderSchedules(ctx, store.Pool))
	reminders := notifications.NewNotificationsServer(store.Pool, &notifications.Config{})
	srv := &WorkflowServer{Store: store, Owner: owner, ReminderSources: reminders}

	save := func(w *pb.Workflow) *pb.Workflow {
		t.Helper()
		out, err := srv.SaveWorkflow(ctx, &pb.SaveWorkflowRequest{UserId: owner, RequestId: uuid.NewString(), Workflow: w})
		require.NoError(t, err)
		return out
	}
	scheduled, err := notifications.CreateReminder(ctx, store.Pool, owner, "Synthetic task", "daily", nil, time.Now().Add(time.Hour), true)
	require.NoError(t, err)
	otherSchedule, err := notifications.CreateReminder(ctx, store.Pool, owner, "Synthetic task", "daily", nil, time.Now().Add(time.Hour), true)
	require.NoError(t, err)
	anyOccurrence := save(&pb.Workflow{
		Name: "Each scheduled task", Enabled: true, Steps: []*pb.WorkflowStep{taskStep("Follow-up")},
		Trigger: &pb.WorkflowTrigger{Kind: &pb.WorkflowTrigger_ReminderTaskStatus{
			ReminderTaskStatus: &pb.ReminderTaskTrigger{ReminderId: scheduled.ID, TargetStatus: completed},
		}},
	})
	fixedDate := proto.CloneOf(anyOccurrence)
	fixedDate.Id, fixedDate.Revision, fixedDate.Name = 0, 0, "One scheduled date"
	fixedDate.GetTrigger().GetReminderTaskStatus().Occurrence = &pb.TaskOccurrence{
		Day: &pb.TaskOccurrence_Date{Date: "2026-11-12"},
	}
	onlyDate := save(fixedDate)

	originTask := uuid.NewString()
	directStep, notificationStep := taskStep("Synthetic task"), reminderStep("Synthetic task")
	producer := save(&pb.Workflow{
		Name: "Task producer", Enabled: true, Steps: []*pb.WorkflowStep{directStep, notificationStep},
		Trigger: &pb.WorkflowTrigger{Kind: &pb.WorkflowTrigger_TaskStatus{TaskStatus: taskRule(originTask, 0, true).GetTaskStatus()}},
	})
	directConsumer := save(workflowOutputConsumer("From task step", producer.Id, directStep.Id))
	reminderConsumer := save(workflowOutputConsumer("From notification step", producer.Id, notificationStep.Id))

	start := workflowNow(t, store)
	require.NoError(t, store.ingest(ctx, taskEvent(originTask, 1, completed, start), start, owner))
	runs, err := store.listWorkflowRuns(ctx, owner)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	require.Equal(t, producer.Id, runs[0].GetWorkflowId())
	runID := runs[0].GetId()
	directID := workflowStepOperation(runID, directStep.Id)
	require.NoError(t, store.recordWorkflowTaskOutput(ctx, runID, directStep.Id, directID, false))
	require.NoError(t, store.recordWorkflowTaskOutput(ctx, runID, directStep.Id, directID, false), "registering again after a retry is safe")

	reminderOperation := workflowStepOperation(runID, notificationStep.Id)
	require.NoError(t, store.recordWorkflowTaskOutput(ctx, runID, notificationStep.Id, reminderOperation, true))
	fireAt := start.Add(time.Minute)
	response, err := reminders.ScheduleReminderOnce(ctx, &notifpb.ScheduleReminderOnceRequest{
		UserId: owner, Title: "Synthetic task", FireAt: timestamppb.New(fireAt), CreateTask: true, RequestId: reminderOperation,
	})
	require.NoError(t, err)
	producedReminder := response.GetReminder().GetId()
	require.Positive(t, producedReminder)

	eventAt := start.Add(time.Minute)
	occurred := func(id string, reminderID int64, originalDay string, revision uint64, state pb.TaskStatus) *pb.Event {
		event := taskEvent(id, revision, state, eventAt)
		change := event.GetTaskStatusChanged()
		change.ReminderId = reminderID
		change.GeneratedTaskDate = originalDay
		change.Date = "13-Nov-2026"
		event.Subject = automationevents.Subject(change.Date, change.TaskId)
		return event
	}
	first, second := uuid.NewString(), uuid.NewString()
	notificationTaskID := automationevents.ReminderTaskID(automationevents.ReminderTaskOperationID(producedReminder, fireAt))
	firstCompletion := occurred(first, scheduled.ID, "12-Nov-2026", 2, completed)
	for _, event := range []*pb.Event{
		occurred(uuid.NewString(), otherSchedule.ID, "12-Nov-2026", 1, completed),
		occurred(uuid.NewString(), 0, "", 1, completed),
		occurred(first, scheduled.ID, "12-Nov-2026", 1, pending),
		firstCompletion,
		firstCompletion,
		occurred(first, scheduled.ID, "12-Nov-2026", 3, pending),
		occurred(first, scheduled.ID, "12-Nov-2026", 4, completed),
		occurred(second, scheduled.ID, "13-Nov-2026", 1, completed),
		occurred(directID, 0, "", 1, completed),
		occurred(directID, 0, "", 2, completed),
		occurred(notificationTaskID, producedReminder, "13-Nov-2026", 1, completed),
		occurred(notificationTaskID, producedReminder, "13-Nov-2026", 2, completed),
	} {
		require.NoError(t, store.ingest(ctx, event, eventAt.Add(3*time.Second), owner))
	}

	runs, err = store.listWorkflowRuns(ctx, owner)
	require.NoError(t, err)
	var fired []int64
	for _, run := range runs {
		if run.GetWorkflowId() == producer.GetId() {
			continue
		}
		fired = append(fired, run.GetWorkflowId())
		require.Equal(t, eventAt, run.GetStartedAt().AsTime(), "the task transition time starts the workflow")
		require.Equal(t, eventAt, run.GetDueAt().AsTime())
	}
	require.ElementsMatch(t, []int64{anyOccurrence.Id, anyOccurrence.Id, onlyDate.Id, directConsumer.Id, reminderConsumer.Id}, fired)
}

func workflowNow(t *testing.T, store *Store) time.Time {
	t.Helper()
	var now time.Time
	require.NoError(t, store.Pool.QueryRow(t.Context(), "SELECT clock_timestamp()").Scan(&now))
	return now.UTC()
}

func workflowOutputConsumer(name string, workflowID int64, stepID string) *pb.Workflow {
	return &pb.Workflow{
		Name: name, Enabled: true, Steps: []*pb.WorkflowStep{taskStep("Follow-up")},
		Trigger: &pb.WorkflowTrigger{Kind: &pb.WorkflowTrigger_WorkflowTaskStatus{
			WorkflowTaskStatus: &pb.WorkflowTaskTrigger{WorkflowId: workflowID, StepId: stepID, TargetStatus: completed},
		}},
	}
}

func TestWorkflowTaskTriggerValidatesSourceAndConcurrentCycles(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	const owner = 42
	srv := &WorkflowServer{Store: store, Owner: owner}
	save := func(server *WorkflowServer, w *pb.Workflow) (*pb.Workflow, error) {
		return server.SaveWorkflow(ctx, &pb.SaveWorkflowRequest{
			UserId: server.Owner, RequestId: uuid.NewString(), Workflow: w,
		})
	}
	newProducer := func(server *WorkflowServer, name string) *pb.Workflow {
		t.Helper()
		w, err := save(server, &pb.Workflow{
			Name: name, Enabled: true, Steps: []*pb.WorkflowStep{reminderStep("Generated notification task")},
			Trigger: &pb.WorkflowTrigger{Kind: &pb.WorkflowTrigger_TaskStatus{TaskStatus: taskRule(uuid.NewString(), 0, true).GetTaskStatus()}},
		})
		require.NoError(t, err)
		return w
	}
	first := newProducer(srv, "First producer")
	second := newProducer(srv, "Second producer")
	other := newProducer(&WorkflowServer{Store: store, Owner: 99}, "Another owner's producer")
	_, err := save(srv, workflowOutputConsumer("Wrong owner", other.Id, other.Steps[0].Id))
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	require.ErrorContains(t, err, "removed workflow")
	_, err = save(srv, workflowOutputConsumer("Removed step", first.Id, uuid.NewString()))
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	require.ErrorContains(t, err, "does not create tasks")
	self := proto.CloneOf(first)
	self.Trigger = workflowOutputConsumer("Self reference", first.Id, first.Steps[0].Id).Trigger
	_, err = save(srv, self)
	require.ErrorContains(t, err, "creates a cycle")

	// Either save can win. The other must see the newly committed edge even
	// though it acquired its request-id lock before the first save finished.
	first.Trigger = workflowOutputConsumer("First depends on second", second.Id, second.Steps[0].Id).Trigger
	second.Trigger = workflowOutputConsumer("Second depends on first", first.Id, first.Steps[0].Id).Trigger
	second.Enabled = false
	var results [2]*pb.Workflow
	var failures [2]error
	var wg sync.WaitGroup
	for i, w := range []*pb.Workflow{first, second} {
		wg.Go(func() { results[i], failures[i] = save(srv, w) })
	}
	wg.Wait()
	if failures[0] == nil {
		require.ErrorContains(t, failures[1], "creates a cycle")
	} else {
		require.ErrorContains(t, failures[0], "creates a cycle")
		require.NoError(t, failures[1])
	}

	consumer, source := results[0], second
	if consumer == nil {
		consumer, source = results[1], first
	}
	source.GetSteps()[0].GetCreateReminder().CreateTask = false
	source.Trigger = &pb.WorkflowTrigger{Kind: &pb.WorkflowTrigger_TaskStatus{TaskStatus: taskRule(uuid.NewString(), 0, true).GetTaskStatus()}}
	_, err = save(srv, source)
	require.NoError(t, err)
	consumer.Enabled = false
	disabled, err := save(srv, consumer)
	require.NoError(t, err, "turning off a workflow with a stale source is always possible")
	disabled.Enabled = true
	_, err = save(srv, disabled)
	require.ErrorContains(t, err, "does not create tasks")
}
