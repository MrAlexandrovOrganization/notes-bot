package automations

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "notes-bot/proto/automation/v1"
)

const workflowStepTTL = 24 * time.Hour

func (s *Store) saveWorkflow(ctx context.Context, user int64, requestID string, workflow *pb.Workflow, trigger workflowMatch, validateTrigger func(context.Context, workflowMatch) error) (*pb.Workflow, error) {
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
		if err = validateTrigger(ctx, trigger); err != nil {
			return nil, err
		}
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

func (s *Store) deleteWorkflow(ctx context.Context, user, id, revision int64) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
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
	_, err := tx.Exec(ctx, query("workflow_enqueue"), trigger.kind, trigger.subject, trigger.value, occurredAt, key, readyAt, readyAt.Add(workflowStepTTL), user)
	return err
}
