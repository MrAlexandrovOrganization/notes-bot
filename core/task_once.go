package core

import (
	"context"
	"errors"
	"strconv"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"notes-bot/core/features"
	"notes-bot/internal/automationevents"
	"notes-bot/internal/taskactions"
	"notes-bot/internal/taskidentity"
	pb "notes-bot/proto/notes"
)

type idempotentTaskStore interface {
	AddTaskOnce(ctx context.Context, date, text, operationID string, reminderID int64) error
}

func (r *realTaskStore) AddTaskOnce(ctx context.Context, date, text, operationID string, reminderID int64) error {
	kind := "task\x00"
	line := text
	if reminderID > 0 {
		kind = "reminder-task\x00" + strconv.FormatInt(reminderID, 10) + "\x00"
		line = taskidentity.WithTaskIdentity(text, taskidentity.Identity{
			ID: automationevents.ReminderTaskID(operationID), ReminderID: reminderID,
		})
	}
	return (&realNoteStore{}).applyDailyOperation(ctx, date, text, operationID, kind, func(path, content string) (string, error) {
		if err := recoverTaskIntent(ctx, path); err != nil {
			return "", err
		}
		return features.AddTaskContent(ctx, content, line)
	})
}

func (s *NotesServer) AddTaskOnce(ctx context.Context, req *pb.AddTaskOnceRequest) (resp *pb.SuccessResponse, err error) {
	defer s.recordRPC(ctx, "AddTaskOnce", &err)
	return s.addTaskOnce(ctx, req)
}

func (s *NotesServer) AddReminderTaskOnce(ctx context.Context, req *pb.AddTaskOnceRequest) (resp *pb.SuccessResponse, err error) {
	defer s.recordRPC(ctx, "AddReminderTaskOnce", &err)
	if req.GetReminderId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "reminder id required")
	}
	return s.addTaskOnce(ctx, req)
}

func (s *NotesServer) addTaskOnce(ctx context.Context, req *pb.AddTaskOnceRequest) (*pb.SuccessResponse, error) {
	if err := validateDate(req.GetDate()); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	if err := validateOperationID(req.GetOperationId()); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	if !taskactions.ValidTitle(req.GetTaskText()) {
		return nil, status.Error(codes.InvalidArgument, "invalid task text")
	}
	if req.GetReminderId() < 0 {
		return nil, status.Error(codes.InvalidArgument, "invalid reminder id")
	}
	store, ok := s.tasks.(idempotentTaskStore)
	if !ok {
		return nil, status.Error(codes.FailedPrecondition, "task store does not support idempotent creation")
	}
	err := store.AddTaskOnce(ctx, req.GetDate(), req.GetTaskText(), req.GetOperationId(), req.GetReminderId())
	if errors.Is(err, ErrOperationConflict) {
		return nil, status.Error(codes.AlreadyExists, "task operation already used with different input")
	}
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to add task")
	}
	return &pb.SuccessResponse{Success: true}, nil
}
