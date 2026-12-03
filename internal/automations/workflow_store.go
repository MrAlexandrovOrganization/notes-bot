package automations

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"notes-bot/internal/automationevents"
	pb "notes-bot/proto/automation/v1"
)

const workflowStepTTL = 24 * time.Hour

func (s *Store) saveWorkflow(ctx context.Context, user int64, requestID string, workflow *pb.Workflow, trigger workflowMatch, validateTrigger func(context.Context, *pb.WorkflowTrigger) error) (*pb.Workflow, error) {
	raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(workflow)
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(raw)
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, query("workflow_lock_request"), user, requestID); err != nil {
		return nil, err
	}
	var inputHash, result []byte
	err = tx.QueryRow(ctx, query("workflow_saved_request"), user, requestID).Scan(&inputHash, &result)
	switch {
	case err == nil:
		if !bytes.Equal(inputHash, hash[:]) {
			return nil, status.Error(codes.AlreadyExists, "request id already used with different workflow")
		}
		out := new(pb.Workflow)
		if err = proto.Unmarshal(result, out); err != nil {
			return nil, err
		}
		return out, tx.Commit(ctx)
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, err
	}
	if workflow.GetEnabled() {
		if err = validateTrigger(ctx, workflow.GetTrigger()); err != nil {
			return nil, err
		}
	}
	if _, err = tx.Exec(ctx, query("workflow_lock_graph"), user); err != nil {
		return nil, err
	}
	if err = validateWorkflowTaskSource(ctx, tx, user, workflow); err != nil {
		return nil, err
	}
	out := proto.CloneOf(workflow)
	if workflow.GetId() == 0 {
		err = tx.QueryRow(ctx, query("workflow_insert"), user, out.GetName(), raw, out.GetEnabled(), trigger.kind, trigger.subject, trigger.value).
			Scan(&out.Id, &out.Revision)
	} else {
		err = tx.QueryRow(ctx, query("workflow_update"), user, out.GetId(), out.GetRevision(), out.GetName(), raw, out.GetEnabled(), trigger.kind, trigger.subject, trigger.value).
			Scan(&out.Id, &out.Revision)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, status.Error(codes.Aborted, "workflow changed while editing")
	}
	if err != nil {
		return nil, err
	}
	if !out.GetEnabled() && workflow.GetId() != 0 {
		if _, err = tx.Exec(ctx, query("workflow_cancel_runs"), user, out.GetId()); err != nil {
			return nil, err
		}
	}
	result, err = proto.Marshal(out)
	if err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, query("workflow_record_save"), user, requestID, hash[:], result); err != nil {
		return nil, err
	}
	return out, tx.Commit(ctx)
}

// The owner graph lock serializes changes to trigger edges and producer steps.
// Validate the full dependency chain so two edits cannot introduce a cycle.
func validateWorkflowTaskSource(ctx context.Context, tx pgx.Tx, user int64, workflow *pb.Workflow) error {
	selected := workflow.GetTrigger().GetWorkflowTaskStatus()
	if selected == nil {
		return nil
	}
	seen := map[int64]bool{workflow.GetId(): true}
	for current := selected; current != nil; {
		id := current.GetWorkflowId()
		if seen[id] {
			return status.Error(codes.InvalidArgument, "workflow task trigger creates a cycle")
		}
		seen[id] = true
		source, err := workflowGraphMember(ctx, tx, user, id)
		if err != nil {
			return err
		}
		if current == selected {
			var sourceError error
			switch {
			case source == nil:
				sourceError = status.Error(codes.InvalidArgument, "workflow trigger references a removed workflow")
			case !workflowStepCreatesTask(findWorkflowStep(source.GetSteps(), selected.GetStepId())):
				sourceError = status.Error(codes.InvalidArgument, "workflow trigger references a step that does not create tasks")
			}
			if sourceError != nil {
				if workflow.GetEnabled() || workflow.GetId() == 0 {
					return sourceError
				}
				prior, err := workflowGraphMember(ctx, tx, user, workflow.GetId())
				if err != nil {
					return err
				}
				priorSource := prior.GetTrigger().GetWorkflowTaskStatus()
				if priorSource.GetWorkflowId() != selected.GetWorkflowId() || priorSource.GetStepId() != selected.GetStepId() {
					return sourceError
				}
			}
		}
		current = source.GetTrigger().GetWorkflowTaskStatus()
	}
	return nil
}

func workflowGraphMember(ctx context.Context, tx pgx.Tx, user, id int64) (*pb.Workflow, error) {
	var raw []byte
	err := tx.QueryRow(ctx, query("workflow_graph_member"), user, id).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	member := new(pb.Workflow)
	if err := proto.Unmarshal(raw, member); err != nil {
		return nil, err
	}
	return member, nil
}

func (s *Store) deleteWorkflow(ctx context.Context, user, id, revision int64) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, query("workflow_lock_graph"), user); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, query("workflow_delete"), user, id, revision)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var deleted bool
		var current int64
		err = tx.QueryRow(ctx, query("workflow_deleted"), user, id).Scan(&deleted, &current)
		if errors.Is(err, pgx.ErrNoRows) {
			return status.Error(codes.NotFound, "workflow not found")
		}
		if err != nil {
			return err
		}
		if deleted && current-1 == revision {
			return tx.Commit(ctx)
		}
		return status.Error(codes.Aborted, "workflow changed while editing")
	}
	if _, err = tx.Exec(ctx, query("workflow_cancel_runs"), user, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) listWorkflows(ctx context.Context, user int64) ([]*pb.Workflow, error) {
	rows, err := s.Pool.Query(ctx, query("workflow_list"), user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var workflows []*pb.Workflow
	for rows.Next() {
		var id, revision int64
		var raw []byte
		if err = rows.Scan(&id, &revision, &raw); err != nil {
			return nil, err
		}
		w := new(pb.Workflow)
		if err = proto.Unmarshal(raw, w); err != nil {
			return nil, err
		}
		w.Id = id
		w.Revision = revision
		workflows = append(workflows, w)
	}
	return workflows, rows.Err()
}

func (s *Store) listWorkflowRuns(ctx context.Context, user int64) ([]*pb.WorkflowRun, error) {
	rows, err := s.Pool.Query(ctx, query("workflow_list_runs"), user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var runs []*pb.WorkflowRun
	for rows.Next() {
		run := new(pb.WorkflowRun)
		var start, due time.Time
		if err = rows.Scan(&run.Id, &run.WorkflowId, &run.WorkflowName, &run.Status, &start, &due); err != nil {
			return nil, err
		}
		run.StartedAt = timestamppb.New(start)
		run.DueAt = timestamppb.New(due)
		runs = append(runs, run)
	}
	return runs, rows.Err()
}

func enqueueWorkflowEvent(ctx context.Context, tx pgx.Tx, user int64, trigger workflowMatch, key string, occurredAt, readyAt time.Time) error {
	return enqueueMatchedWorkflows(ctx, tx, user, trigger, key, occurredAt, readyAt, nil)
}

func enqueueMatchedWorkflows(ctx context.Context, tx pgx.Tx, user int64, trigger workflowMatch, key string, occurredAt, readyAt time.Time, ids []int64) error {
	_, err := tx.Exec(ctx, query("workflow_enqueue"), trigger.kind, trigger.subject, trigger.value, occurredAt, key,
		readyAt, readyAt.Add(workflowStepTTL), user, ids)
	return err
}

func (s *Store) recordWorkflowTaskOutput(ctx context.Context, runID int64, stepID, operation string, reminder bool) error {
	_, err := s.Pool.Exec(ctx, query("workflow_record_task_output"), runID, stepID, operation, reminder)
	return err
}

func enqueueWorkflowTaskStatus(ctx context.Context, tx pgx.Tx, user int64, event *pb.Event) error {
	change := event.GetTaskStatusChanged()
	at := event.GetOccurredAt().AsTime()
	value := strconv.Itoa(int(change.GetAfter()))
	direct := workflowMatch{workflowTask, event.GetSubject(), value}
	if err := enqueueWorkflowEvent(ctx, tx, user, direct, event.GetSource()+":"+event.GetId(), at, at); err != nil {
		return err
	}
	// Each generated task gets one run per listening workflow even across a
	// repeated status transition. The start time is the transition time.
	key := "task:" + change.GetTaskId()
	var workflowID int64
	var stepID string
	var err error
	switch {
	case change.GetReminderId() > 0:
		match := workflowMatch{workflowReminderTask, automationevents.ReminderSubject(change.GetReminderId()), value}
		if err = enqueueScheduledTaskWorkflows(ctx, tx, user, match, key, at, change); err != nil {
			return err
		}
		err = tx.QueryRow(ctx, query("workflow_reminder_task_source"), change.GetReminderId(), user).Scan(&workflowID, &stepID)
	case change.GetAutomationRuleId() == 0:
		err = tx.QueryRow(ctx, query("workflow_direct_task_source"), change.GetTaskId(), user).Scan(&workflowID, &stepID)
	default:
		// Earlier automation rules have their own distinct producer IDs.
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	output := workflowMatch{workflowProducedTask, workflowTaskSubject(workflowID, stepID), value}
	return enqueueWorkflowEvent(ctx, tx, user, output, key, at, at)
}

func enqueueScheduledTaskWorkflows(ctx context.Context, tx pgx.Tx, user int64, match workflowMatch, key string, at time.Time, change *pb.TaskStatusChanged) error {
	rows, err := tx.Query(ctx, query("workflow_reminder_task_matches"), match.subject, match.value, at, user)
	if err != nil {
		return err
	}
	defer rows.Close()
	var matches []int64
	for rows.Next() {
		var id int64
		var raw []byte
		if err = rows.Scan(&id, &raw); err != nil {
			return err
		}
		workflow := new(pb.Workflow)
		if err = proto.Unmarshal(raw, workflow); err != nil {
			return err
		}
		if t := workflow.GetTrigger().GetReminderTaskStatus(); t != nil && matchesOccurrence(t.GetOccurrence(), change) {
			matches = append(matches, id)
		}
	}
	if err = rows.Err(); err != nil || len(matches) == 0 {
		return err
	}
	return enqueueMatchedWorkflows(ctx, tx, user, match, key, at, at, matches)
}
