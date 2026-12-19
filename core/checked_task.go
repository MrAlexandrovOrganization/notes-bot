package core

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"notes-bot/core/features"
	pb "notes-bot/proto/notes"
	"os"
)

type taskSelection struct{ text, hash string }

func (s *NotesServer) SetCheckedTask(ctx context.Context, req *pb.SetTaskStatusRequest) (_ *pb.SuccessResponse, err error) {
	defer s.recordRPC(ctx, "SetCheckedTask", &err)
	if validateDate(req.GetDate()) != nil || (req.TaskId == "" && (req.TaskIndex < 0 || req.ExpectedContentHash == "")) {
		return nil, status.Error(codes.InvalidArgument, "missing task selection")
	}
	if req.TaskId != "" && uuid.Validate(req.TaskId) != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid task identity")
	}
	var target features.TaskState
	switch req.Status {
	case pb.TaskStatus_TASK_STATUS_PENDING:
		target = features.TaskStatePending
	case pb.TaskStatus_TASK_STATUS_COMPLETED:
		target = features.TaskStateCompleted
	case pb.TaskStatus_TASK_STATUS_REJECTED:
		target = features.TaskStateRejected
	default:
		return nil, status.Error(codes.InvalidArgument, "invalid task state")
	}
	store, ok := s.tasks.(interface {
		changeSelectedTask(context.Context, string, int, string, *features.TaskState, *taskSelection) error
	})
	if !ok {
		return nil, status.Error(codes.Unimplemented, "checked updates unavailable")
	}
	err = store.changeSelectedTask(ctx, req.Date, int(req.TaskIndex), req.TaskId, &target, &taskSelection{req.ExpectedText, req.ExpectedContentHash})
	if errors.Is(err, errTaskNotFound) || errors.Is(err, errTaskIndex) || errors.Is(err, os.ErrNotExist) || status.Code(err) == codes.FailedPrecondition {
		return nil, status.Error(codes.FailedPrecondition, "task changed")
	}
	if err != nil {
		return nil, status.Error(codes.Internal, "task transition failed")
	}
	return &pb.SuccessResponse{Success: true}, nil
}
