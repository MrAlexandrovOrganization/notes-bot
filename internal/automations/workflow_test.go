package automations

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "notes-bot/proto/automation/v1"
	loc "notes-bot/proto/location/v1"
)

const (
	pending   = pb.TaskStatus_TASK_STATUS_PENDING
	completed = pb.TaskStatus_TASK_STATUS_COMPLETED
)

func taskCondition(title, stepID string, want pb.TaskStatus) *pb.WorkflowCondition {
	return &pb.WorkflowCondition{Kind: &pb.WorkflowCondition_Task{Task: &pb.WorkflowTaskCondition{Text: title, CreatedByStep: stepID, Status: want}}}
}

func conditionGroup(any bool, conditions ...*pb.WorkflowCondition) *pb.WorkflowCondition {
	return &pb.WorkflowCondition{Kind: &pb.WorkflowCondition_Group{Group: &pb.WorkflowConditionGroup{Any: any, Conditions: conditions}}}
}

func taskStep(title string) *pb.WorkflowStep {
	return &pb.WorkflowStep{Id: uuid.NewString(), Kind: &pb.WorkflowStep_CreateTask{CreateTask: title}}
}

func reminderStep(title string) *pb.WorkflowStep {
	return &pb.WorkflowStep{Id: uuid.NewString(), Kind: &pb.WorkflowStep_CreateReminder{CreateReminder: &pb.WorkflowReminder{Title: title, CreateTask: true}}}
}

func branchStep(condition *pb.WorkflowCondition, thenSteps, elseSteps []*pb.WorkflowStep) *pb.WorkflowStep {
	return &pb.WorkflowStep{Id: uuid.NewString(), Kind: &pb.WorkflowStep_Branch{Branch: &pb.WorkflowBranch{Condition: condition, ThenSteps: thenSteps, ElseSteps: elseSteps}}}
}

func placeWorkflow(placeID string, steps ...*pb.WorkflowStep) *pb.Workflow {
	return &pb.Workflow{
		Name: "At the shop", Enabled: true,
		Trigger: &pb.WorkflowTrigger{Kind: &pb.WorkflowTrigger_Place{Place: &pb.PlaceTrigger{PlaceId: placeID, Transition: "enter"}}},
		Steps:   steps,
	}
}

func TestWorkflowDependencyScope(t *testing.T) {
	created := taskStep("Handle groceries")
	use := branchStep(taskCondition("", created.GetId(), pending), []*pb.WorkflowStep{reminderStep("Check groceries")}, nil)
	w := placeWorkflow(uuid.NewString(), created, use)
	_, err := validateWorkflow(w)
	require.NoError(t, err)
	w.Steps = []*pb.WorkflowStep{use, created}
	_, err = validateWorkflow(w)
	require.EqualError(t, err, "task condition references a step that is not always executed earlier")
	w.Steps = []*pb.WorkflowStep{branchStep(taskCondition("Buy groceries", "", pending), []*pb.WorkflowStep{created, use}, nil)}
	_, err = validateWorkflow(w)
	require.NoError(t, err)
	w.Steps = []*pb.WorkflowStep{branchStep(taskCondition("Buy groceries", "", pending), []*pb.WorkflowStep{created}, nil), use}
	_, err = validateWorkflow(w)
	require.EqualError(t, err, "task condition references a step that is not always executed earlier")
}

func TestWorkflowTaskConditionSources(t *testing.T) {
	const date = "02-Dec-2026"
	taskID := uuid.NewString()
	for _, tc := range []struct {
		name      string
		condition *pb.WorkflowTaskCondition
		wantError string
	}{
		{name: "existing task", condition: &pb.WorkflowTaskCondition{Date: date, TaskId: taskID, TaskLabel: "Stored title"}},
		{name: "planned task", condition: &pb.WorkflowTaskCondition{Date: date, ReminderId: 23, TaskLabel: "Planned title"}},
		{name: "legacy title", condition: &pb.WorkflowTaskCondition{Text: "Existing title"}},
		{name: "legacy title with day", condition: &pb.WorkflowTaskCondition{Date: date, Text: "Existing title"}},
		{name: "task has no selected date", condition: &pb.WorkflowTaskCondition{TaskId: taskID}, wantError: "invalid task condition id or date"},
		{name: "task has invalid id", condition: &pb.WorkflowTaskCondition{Date: date, TaskId: "invalid"}, wantError: "invalid task condition id or date"},
		{name: "reminder has no selected date", condition: &pb.WorkflowTaskCondition{ReminderId: 23}, wantError: "invalid task condition occurrence date"},
		{name: "reminder has invalid occurrence date", condition: &pb.WorkflowTaskCondition{Date: "31-Feb-2026", ReminderId: 23}, wantError: "invalid task condition occurrence date"},
		{name: "negative reminder id", condition: &pb.WorkflowTaskCondition{Date: date, ReminderId: -23}, wantError: "invalid task condition reminder id"},
		{name: "multiple sources", condition: &pb.WorkflowTaskCondition{Date: date, TaskId: taskID, ReminderId: 23}, wantError: "task condition must select one source"},
		{name: "title and id conflict", condition: &pb.WorkflowTaskCondition{Date: date, Text: "Task", TaskId: taskID}, wantError: "task condition must select one source"},
		{name: "label alone", condition: &pb.WorkflowTaskCondition{Date: date, TaskLabel: "Display only"}, wantError: "task condition must select one source"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.condition.Status = pending
			err := validateWorkflowTaskCondition(tc.condition, nil)
			if tc.wantError == "" {
				require.NoError(t, err)
			} else {
				require.EqualError(t, err, tc.wantError)
			}
		})
	}
}

type workflowLocationFake struct {
	places []*loc.Place
	events []*loc.PlaceEvent
	err    error
}

func (f *workflowLocationFake) ListPlaces(context.Context, *loc.ListPlacesRequest, ...grpc.CallOption) (*loc.ListPlacesResponse, error) {
	return &loc.ListPlacesResponse{Places: f.places}, f.err
}

func (f *workflowLocationFake) ListEvents(_ context.Context, req *loc.ListEventsRequest, _ ...grpc.CallOption) (*loc.ListEventsResponse, error) {
	out := &loc.ListEventsResponse{NextSequence: req.GetAfterSequence()}
	for _, event := range f.events {
		if event.GetSequence() > req.GetAfterSequence() {
			out.Events = append(out.Events, event)
			out.NextSequence = event.GetSequence()
		}
	}
	return out, f.err
}

type workflowActionFake struct {
	created            map[string]string
	createdRequests    []string
	checkedCreatedDate string
	checkedCreatedID   string
	checkedTaskText    string
	checkedReminder    int64
	checkedOccurrence  string
	reminderTaskStatus pb.TaskStatus
	reminderTaskErr    error
	reminders          []workflowTestReminder
}

type workflowTestReminder struct {
	user       int64
	title      string
	fireAt     time.Time
	createTask bool
	requestID  string
}

func (f *workflowActionFake) TaskStatus(_ context.Context, date, id, text string) (pb.TaskStatus, error) {
	f.checkedTaskText = text
	if id != "" {
		f.checkedCreatedDate, f.checkedCreatedID = date, id
		if f.created[id] == date {
			return pending, nil
		}
		return pb.TaskStatus_TASK_STATUS_UNSPECIFIED, nil
	}
	switch text {
	case "Buy groceries":
		return pending, nil
	case "Plan week":
		return completed, nil
	default:
		return pb.TaskStatus_TASK_STATUS_UNSPECIFIED, nil
	}
}

func (f *workflowActionFake) ReminderTaskStatus(_ context.Context, date string, reminderID int64) (pb.TaskStatus, error) {
	f.checkedOccurrence, f.checkedReminder = date, reminderID
	return f.reminderTaskStatus, f.reminderTaskErr
}

func (f *workflowActionFake) CreateTask(_ context.Context, date, _, taskID, requestID string) error {
	f.createdRequests = append(f.createdRequests, requestID)
	if f.created[taskID] == "" {
		f.created[taskID] = date
		// Simulate that Core wrote the task but the client never got its reply.
		return status.Error(codes.Unavailable, "synthetic lost reply")
	}
	if f.created[taskID] != date {
		return status.Error(codes.AlreadyExists, "synthetic task retry conflict")
	}
	return nil
}

func (f *workflowActionFake) CreateReminder(_ context.Context, user int64, title string, fireAt time.Time, createTask bool, requestID string) (int64, error) {
	f.reminders = append(f.reminders, workflowTestReminder{user, title, fireAt, createTask, requestID})
	return int64(len(f.reminders)), nil
}

func TestWorkflowEvaluatesSelectedTaskAndPlannedOccurrence(t *testing.T) {
	const selectedDate = "02-Dec-2026"
	const reminderID = 42
	taskID := uuid.NewString()
	actions := &workflowActionFake{created: map[string]string{taskID: selectedDate}}
	srv := &WorkflowServer{Tasks: actions}
	dueAt := time.Date(2026, time.December, 9, 15, 0, 0, 0, time.UTC)
	testCondition := func(task *pb.WorkflowTaskCondition) (bool, error) {
		condition := &pb.WorkflowCondition{Kind: &pb.WorkflowCondition_Task{Task: task}}
		return srv.matchesWorkflowCondition(t.Context(), condition, 1, dueAt, workflowRunState{})
	}
	matched, err := testCondition(&pb.WorkflowTaskCondition{Date: selectedDate, TaskId: taskID, TaskLabel: "Outdated title", Status: pending})
	require.NoError(t, err)
	require.True(t, matched)
	require.Equal(t, selectedDate, actions.checkedCreatedDate)
	require.Equal(t, taskID, actions.checkedCreatedID)
	require.Empty(t, actions.checkedTaskText)

	planned := &pb.WorkflowTaskCondition{Date: selectedDate, ReminderId: reminderID, TaskLabel: "Reminded task", Status: completed}
	matched, err = testCondition(planned)
	require.NoError(t, err)
	require.False(t, matched, "a task that has not appeared cannot satisfy a status condition")
	require.Equal(t, selectedDate, actions.checkedOccurrence)
	require.EqualValues(t, reminderID, actions.checkedReminder)
	actions.reminderTaskStatus = completed
	matched, err = testCondition(planned)
	require.NoError(t, err)
	require.True(t, matched)

	actions.reminderTaskErr = status.Error(codes.FailedPrecondition, "ambiguous test occurrence")
	matched, err = testCondition(planned)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	require.False(t, matched)
}

func TestWorkflowPlaceRunWaitsRetriesAndUsesCreatedTask(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	placeID := uuid.NewString()
	location := &workflowLocationFake{places: []*loc.Place{{Id: placeID, Name: "Shop", Version: 2}}}
	actions := &workflowActionFake{created: make(map[string]string)}
	const owner = 42
	server := WorkflowServer{Store: store, Owner: owner, Location: location, Tasks: actions, Reminders: actions}
	created := taskStep("Check the shopping list")
	wait := &pb.WorkflowStep{Id: uuid.NewString(), Kind: &pb.WorkflowStep_WaitSeconds{WaitSeconds: 10}}
	notice := reminderStep("Shopping list still unchecked")
	secondCheck := branchStep(taskCondition("", created.GetId(), pending), []*pb.WorkflowStep{notice}, nil)
	condition := conditionGroup(false, taskCondition("Plan week", "", completed), conditionGroup(true,
		taskCondition("Missing task", "", pending), taskCondition("Buy groceries", "", pending)))
	original := placeWorkflow(placeID, branchStep(condition, []*pb.WorkflowStep{created, wait, secondCheck}, nil))
	req := &pb.SaveWorkflowRequest{UserId: owner, RequestId: uuid.NewString(), Workflow: original}
	saved, err := server.SaveWorkflow(ctx, req)
	require.NoError(t, err)
	location.err = errors.New("synthetic outage during save replay")
	again, err := server.SaveWorkflow(ctx, req)
	require.NoError(t, err)
	require.True(t, proto.Equal(saved, again))
	location.err = nil

	now := time.Now().UTC().Truncate(time.Microsecond).Add(time.Microsecond)
	newEvent := func(sequence, version int64, at time.Time, transition string) *loc.PlaceEvent {
		return &loc.PlaceEvent{Sequence: sequence, PlaceId: placeID, PlaceVersion: version, Transition: transition,
			OccurredAt: timestamppb.New(at), ConfirmedAt: timestamppb.New(at)}
	}
	location.events = []*loc.PlaceEvent{
		newEvent(1, 2, now.Add(-time.Hour), "entered"),
		newEvent(2, 1, now, "entered"),
		newEvent(3, 2, now, "exited"),
		newEvent(4, 2, now, "entered"),
	}
	require.NoError(t, server.PollLocation(ctx))
	require.NoError(t, server.PollLocation(ctx))
	runs, err := server.ListWorkflowRuns(ctx, &pb.ListWorkflowRunsRequest{UserId: owner})
	require.NoError(t, err)
	require.Len(t, runs.GetRuns(), 1)

	found, err := server.runNext(ctx, now)
	require.NoError(t, err)
	require.True(t, found, "first branch should select its Then steps")
	found, err = server.runNext(ctx, now)
	require.ErrorContains(t, err, "synthetic lost reply")
	require.True(t, found)
	found, err = server.runNext(ctx, now.Add(time.Second))
	require.NoError(t, err)
	require.False(t, found)
	resume := now.Add(5 * time.Second)
	found, err = server.runNext(ctx, resume)
	require.NoError(t, err)
	require.True(t, found)
	require.Len(t, actions.created, 1)
	require.Len(t, actions.createdRequests, 2)
	require.Equal(t, actions.createdRequests[0], actions.createdRequests[1])
	found, err = server.runNext(ctx, resume)
	require.NoError(t, err)
	require.True(t, found, "wait should persist a later due time")
	found, err = server.runNext(ctx, resume.Add(9*time.Second))
	require.NoError(t, err)
	require.False(t, found)
	require.Empty(t, actions.reminders)

	saved.Steps[0].GetBranch().ThenSteps[2].GetBranch().ThenSteps[0].GetCreateReminder().Title = "Edited reminder"
	saved, err = server.SaveWorkflow(ctx, &pb.SaveWorkflowRequest{UserId: owner, RequestId: uuid.NewString(), Workflow: saved})
	require.NoError(t, err)
	require.EqualValues(t, 2, saved.GetRevision())
	sameTime := resume.Add(10 * time.Second)
	found, err = server.runNext(ctx, sameTime)
	require.NoError(t, err)
	require.True(t, found, "condition should read the created task")
	require.Equal(t, actions.createdRequests[0], actions.checkedCreatedID)
	require.Equal(t, actions.created[actions.checkedCreatedID], actions.checkedCreatedDate)
	found, err = server.runNext(ctx, sameTime)
	require.NoError(t, err)
	require.True(t, found)
	require.Len(t, actions.reminders, 1)
	require.Equal(t, "Shopping list still unchecked", actions.reminders[0].title, "run keeps its original revision")
	require.EqualValues(t, owner, actions.reminders[0].user)
	require.True(t, sameTime.Equal(actions.reminders[0].fireAt))
	require.True(t, actions.reminders[0].createTask)
	runs, err = server.ListWorkflowRuns(ctx, &pb.ListWorkflowRunsRequest{UserId: owner})
	require.NoError(t, err)
	require.Equal(t, "completed", runs.GetRuns()[0].GetStatus())
}

func TestWorkflowCoreIngestAndHistoryShareLegacyTransaction(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	const owner = 42
	taskID := uuid.NewString()
	legacy := taskRule(taskID, 0, true)
	require.NoError(t, store.Create(ctx, owner, uuid.NewString(), legacy))
	w := &pb.Workflow{
		Name: "Task changed", Enabled: true, Steps: []*pb.WorkflowStep{taskStep("Follow-up")},
		Trigger: &pb.WorkflowTrigger{Kind: &pb.WorkflowTrigger_TaskStatus{TaskStatus: legacy.GetTaskStatus()}},
	}
	srv := &WorkflowServer{Store: store, Owner: owner}
	saved, err := srv.SaveWorkflow(ctx, &pb.SaveWorkflowRequest{UserId: owner, RequestId: uuid.NewString(), Workflow: w})
	require.NoError(t, err)
	other := &WorkflowServer{Store: store, Owner: 99}
	_, err = other.SaveWorkflow(ctx, &pb.SaveWorkflowRequest{UserId: other.Owner, RequestId: uuid.NewString(), Workflow: w})
	require.NoError(t, err)
	now := time.Now().UTC()
	event := taskEvent(taskID, 1, completed, now)
	require.NoError(t, store.ingest(ctx, event, now, owner))
	require.NoError(t, store.ingest(ctx, event, now, owner))
	legacyExecutions, err := store.Executions(ctx, owner)
	require.NoError(t, err)
	require.Len(t, legacyExecutions, 1)
	runs, err := srv.ListWorkflowRuns(ctx, &pb.ListWorkflowRunsRequest{UserId: owner})
	require.NoError(t, err)
	require.Len(t, runs.GetRuns(), 1)
	require.Equal(t, saved.GetId(), runs.GetRuns()[0].GetWorkflowId())
	runs, err = other.ListWorkflowRuns(ctx, &pb.ListWorkflowRunsRequest{UserId: other.Owner})
	require.NoError(t, err)
	require.Empty(t, runs.GetRuns())

	_, err = srv.DeleteWorkflow(ctx, &pb.DeleteWorkflowRequest{UserId: owner, Id: saved.GetId(), Revision: saved.GetRevision() + 1})
	require.Equal(t, codes.Aborted, status.Code(err))
	req := &pb.DeleteWorkflowRequest{UserId: owner, Id: saved.GetId(), Revision: saved.GetRevision()}
	_, err = srv.DeleteWorkflow(ctx, req)
	require.NoError(t, err)
	_, err = srv.DeleteWorkflow(ctx, req)
	require.NoError(t, err)
	runs, err = srv.ListWorkflowRuns(ctx, &pb.ListWorkflowRunsRequest{UserId: owner})
	require.NoError(t, err)
	require.Equal(t, "cancelled", runs.GetRuns()[0].GetStatus())
}

func TestWorkflowEndsAfterFinalWait(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	const owner = 42
	srv := &WorkflowServer{Store: store, Owner: owner}
	taskID := uuid.NewString()
	w := &pb.Workflow{
		Name: "Wait", Enabled: true,
		Steps:   []*pb.WorkflowStep{{Id: uuid.NewString(), Kind: &pb.WorkflowStep_WaitSeconds{WaitSeconds: 10}}},
		Trigger: &pb.WorkflowTrigger{Kind: &pb.WorkflowTrigger_TaskStatus{TaskStatus: taskRule(taskID, 0, true).GetTaskStatus()}},
	}
	_, err := srv.SaveWorkflow(ctx, &pb.SaveWorkflowRequest{UserId: owner, RequestId: uuid.NewString(), Workflow: w})
	require.NoError(t, err)
	transitionAt := time.Now().UTC().Truncate(time.Microsecond)
	polledAt := transitionAt.Add(6 * time.Second)
	require.NoError(t, store.ingest(ctx, taskEvent(taskID, 1, completed, transitionAt), polledAt, owner))
	found, err := srv.runNext(ctx, polledAt)
	require.NoError(t, err)
	require.True(t, found)
	runs, err := srv.ListWorkflowRuns(ctx, &pb.ListWorkflowRunsRequest{UserId: owner})
	require.NoError(t, err)
	require.Equal(t, "pending", runs.GetRuns()[0].GetStatus())
	require.Equal(t, transitionAt.Add(10*time.Second), runs.GetRuns()[0].GetDueAt().AsTime())
	found, err = srv.runNext(ctx, transitionAt.Add(10*time.Second))
	require.NoError(t, err)
	require.True(t, found)
	runs, err = srv.ListWorkflowRuns(ctx, &pb.ListWorkflowRunsRequest{UserId: owner})
	require.NoError(t, err)
	require.Equal(t, "completed", runs.GetRuns()[0].GetStatus())
}
