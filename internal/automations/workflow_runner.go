package automations

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"notes-bot/internal/taskidentity"
	pb "notes-bot/proto/automation/v1"
)

const (
	workflowLease      = 45 * time.Second
	workflowStepLimit  = 15 * time.Second
	workflowMaxRetries = 24
)

type workflowRunState struct {
	PendingSteps     []string          `json:"pending_steps"`
	CreatedTaskDates map[string]string `json:"task_dates,omitempty"`
	ReminderTaskIDs  map[string]string `json:"reminder_task_ids,omitempty"`
}

type workflowJob struct {
	id                int64
	leaseToken        string
	payload, rawState []byte
	dueAt, expiresAt  time.Time
	attempts          int
}

func (s *WorkflowServer) Run(ctx context.Context, onError func()) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		for range 32 {
			found, err := s.runNext(ctx, time.Now().UTC())
			if err != nil && ctx.Err() == nil {
				onError()
			}
			if !found || ctx.Err() != nil {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Store) claimWorkflow(ctx context.Context, user int64, now time.Time) (*workflowJob, error) {
	if _, err := s.Pool.Exec(ctx, query("workflow_expire_runs"), user, now); err != nil {
		return nil, err
	}
	job := &workflowJob{leaseToken: uuid.NewString()}
	err := s.Pool.QueryRow(ctx, query("workflow_claim"), user, now, job.leaseToken, now.Add(workflowLease)).
		Scan(&job.id, &job.payload, &job.rawState, &job.dueAt, &job.expiresAt, &job.attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return job, nil
}

func (s *WorkflowServer) runNext(ctx context.Context, now time.Time) (bool, error) {
	wallStart := time.Now()
	claimCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	job, err := s.Store.claimWorkflow(claimCtx, s.Owner, now)
	cancel()
	if err != nil || job == nil {
		return false, err
	}
	remaining := job.expiresAt.Sub(now) - time.Since(wallStart)
	stepCtx, cancel := context.WithTimeout(ctx, min(remaining, workflowStepLimit))
	state, dueAt, stepErr := s.runStep(stepCtx, job, now)
	cancel()

	finished := now.Add(time.Since(wallStart))
	stateBytes, err := json.Marshal(state)
	if err != nil {
		return true, err
	}
	stateStatus := "pending"
	retryAt, expiresAt := dueAt, dueAt.Add(workflowStepTTL)
	if stepErr != nil {
		stateBytes, dueAt, expiresAt = job.rawState, job.dueAt, job.expiresAt
		retryAt = finished.Add(workflowBackoff(job.attempts))
		if job.attempts >= workflowMaxRetries || !retryAt.Before(expiresAt) || !retryWorkflowStep(stepErr) {
			stateStatus = "failed"
		}
	} else if len(state.PendingSteps) == 0 && !dueAt.After(now) {
		stateStatus = "completed"
	}
	ackCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err = s.Store.Pool.Exec(ackCtx, query("workflow_progress"), s.Owner, job.id, job.leaseToken, finished, stateStatus, stateBytes, dueAt, retryAt, expiresAt, stepErr == nil)
	return true, errors.Join(err, stepErr)
}

func workflowBackoff(attempt int) time.Duration {
	return min(5*time.Minute, time.Duration(1<<min(attempt, 8))*2*time.Second)
}

func retryWorkflowStep(err error) bool {
	switch status.Code(err) {
	case codes.InvalidArgument, codes.AlreadyExists, codes.NotFound, codes.FailedPrecondition, codes.PermissionDenied, codes.Unauthenticated, codes.DataLoss:
		return false
	default:
		return true
	}
}

func (s *WorkflowServer) runStep(ctx context.Context, job *workflowJob, now time.Time) (workflowRunState, time.Time, error) {
	var state workflowRunState
	workflow := new(pb.Workflow)
	if err := proto.Unmarshal(job.payload, workflow); err != nil {
		return state, now, status.Error(codes.DataLoss, "unreadable workflow")
	}
	if err := json.Unmarshal(job.rawState, &state); err != nil {
		return state, now, status.Error(codes.DataLoss, "unreadable run state")
	}
	if state.PendingSteps == nil {
		state.PendingSteps = workflowStepIDs(workflow.GetSteps())
	}
	if len(state.PendingSteps) == 0 {
		return state, now, nil
	}
	step := findWorkflowStep(workflow.GetSteps(), state.PendingSteps[0])
	if step == nil {
		return state, now, status.Error(codes.DataLoss, "workflow step is missing")
	}
	state.PendingSteps = state.PendingSteps[1:]
	if state.CreatedTaskDates == nil {
		state.CreatedTaskDates = make(map[string]string)
	}
	// The persisted due time and derived UUIDs never change on a retry, even
	// when an external write succeeded and its response was lost.
	operation := workflowStepOperation(job.id, step.GetId())
	switch value := step.GetKind().(type) {
	case *pb.WorkflowStep_CreateTask:
		if s.Tasks == nil {
			return state, now, status.Error(codes.Unavailable, "task service is unavailable")
		}
		if err := s.Store.recordWorkflowTaskOutput(ctx, job.id, step.GetId(), operation, false); err != nil {
			return state, now, err
		}
		date := s.Store.Day.Date(job.dueAt)
		err := s.Tasks.CreateTask(ctx, date, value.CreateTask, operation, operation)
		state.CreatedTaskDates[step.GetId()] = date
		return state, now, err
	case *pb.WorkflowStep_CreateReminder:
		if s.Reminders == nil {
			return state, now, status.Error(codes.Unavailable, "notification service is unavailable")
		}
		r := value.CreateReminder
		fireAt := job.dueAt.Add(time.Duration(r.GetDelayMinutes()) * time.Minute)
		if !r.GetCreateTask() {
			_, err := s.Reminders.CreateReminder(ctx, s.Owner, r.GetTitle(), fireAt, false, operation)
			return state, now, err
		}
		if err := s.Store.recordWorkflowTaskOutput(ctx, job.id, step.GetId(), operation, true); err != nil {
			return state, now, err
		}
		reminderID, err := s.Reminders.CreateReminder(ctx, s.Owner, r.GetTitle(), fireAt, true, operation)
		if err != nil {
			return state, now, err
		}
		if reminderID <= 0 {
			return state, now, status.Error(codes.Unavailable, "reminder id is missing")
		}
		if state.ReminderTaskIDs == nil {
			state.ReminderTaskIDs = make(map[string]string)
		}
		state.CreatedTaskDates[step.GetId()] = s.Store.Day.Date(fireAt)
		state.ReminderTaskIDs[step.GetId()] = taskidentity.ReminderTaskID(taskidentity.ReminderTaskOperationID(reminderID, fireAt))
		return state, now, nil
	case *pb.WorkflowStep_WaitSeconds:
		// The initial due time comes from the trigger; subsequent steps inherit
		// the preceding step's progress. Polling late does not restart the wait.
		return state, job.dueAt.Add(time.Duration(value.WaitSeconds) * time.Second), nil
	case *pb.WorkflowStep_Branch:
		passed, err := s.matchesWorkflowCondition(ctx, value.Branch.GetCondition(), job.id, job.dueAt, state)
		if err != nil {
			return state, now, err
		}
		next := value.Branch.GetElseSteps()
		if passed {
			next = value.Branch.GetThenSteps()
		}
		state.PendingSteps = append(workflowStepIDs(next), state.PendingSteps...)
		return state, now, nil
	default:
		return state, now, status.Error(codes.DataLoss, "workflow step kind is missing")
	}
}

func (s *WorkflowServer) matchesWorkflowCondition(ctx context.Context, condition *pb.WorkflowCondition, runID int64, dueAt time.Time, state workflowRunState) (bool, error) {
	switch value := condition.GetKind().(type) {
	case *pb.WorkflowCondition_Group:
		any := value.Group.GetAny()
		for _, child := range value.Group.GetConditions() {
			passed, err := s.matchesWorkflowCondition(ctx, child, runID, dueAt, state)
			if err != nil || passed == any {
				return passed, err
			}
		}
		return !any, nil
	case *pb.WorkflowCondition_Task:
		if s.Tasks == nil {
			return false, status.Error(codes.Unavailable, "task service is unavailable")
		}
		task := value.Task
		date, id := task.GetDate(), task.GetTaskId()
		if reminderID := task.GetReminderId(); reminderID > 0 {
			current, err := s.Tasks.ReminderTaskStatus(ctx, date, reminderID)
			return err == nil && current == task.GetStatus(), err
		}
		if stepID := task.GetCreatedByStep(); stepID != "" {
			date, id = state.CreatedTaskDates[stepID], state.ReminderTaskIDs[stepID]
			if date == "" {
				return false, status.Error(codes.DataLoss, "created task is missing from run state")
			}
			if id == "" {
				id = workflowStepOperation(runID, stepID)
			}
		} else if date == "" {
			date = s.Store.Day.Date(dueAt)
		}
		current, err := s.Tasks.TaskStatus(ctx, date, id, task.GetText())
		return err == nil && current == task.GetStatus(), err
	default:
		return false, status.Error(codes.DataLoss, "workflow condition kind is missing")
	}
}

func workflowStepOperation(runID int64, stepID string) string {
	key := "notes-bot:workflow:" + strconv.FormatInt(runID, 10) + ":" + stepID
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(key)).String()
}

func workflowStepIDs(steps []*pb.WorkflowStep) []string {
	ids := make([]string, len(steps))
	for i, step := range steps {
		ids[i] = step.GetId()
	}
	return ids
}

func findWorkflowStep(steps []*pb.WorkflowStep, id string) *pb.WorkflowStep {
	for _, step := range steps {
		if step.GetId() == id {
			return step
		}
		if branch := step.GetBranch(); branch != nil {
			if found := findWorkflowStep(branch.GetThenSteps(), id); found != nil {
				return found
			}
			if found := findWorkflowStep(branch.GetElseSteps(), id); found != nil {
				return found
			}
		}
	}
	return nil
}
