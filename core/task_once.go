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
	AddTaskOnce(ctx context.Context, date, text, operationID string, origin taskidentity.Origin) error
}

func (r *realTaskStore) AddTaskOnce(ctx context.Context, date, text, operationID string, origin taskidentity.Origin) error {
	kind := "task\x00"
	line := text
	identity := taskidentity.Identity{Origin: origin}
	switch {
	case origin.ReminderID > 0:
		kind = "reminder-task\x00" + strconv.FormatInt(origin.ReminderID, 10) + "\x00"
		identity.ID = automationevents.ReminderTaskID(operationID)
	case origin.AutomationRuleID > 0:
		kind = "automation-task\x00" + strconv.FormatInt(origin.AutomationRuleID, 10) + "\x00"
		identity.ID = automationevents.AutomationTaskID(operationID)
	}
	if identity.ID != "" {
		identity.GeneratedTaskDate = date
		line = taskidentity.WithTaskIdentity(text, identity)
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
	if req.GetAutomationRuleId() != 0 {
		return nil, status.Error(codes.InvalidArgument, "automation origin requires AddAutomationTaskOnce")
	}
	return s.addTaskOnce(ctx, req)
}

func (s *NotesServer) AddReminderTaskOnce(ctx context.Context, req *pb.AddTaskOnceRequest) (resp *pb.SuccessResponse, err error) {
	defer s.recordRPC(ctx, "AddReminderTaskOnce", &err)
	if req.GetReminderId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "reminder id required")
	}
	if req.GetAutomationRuleId() != 0 {
		return nil, status.Error(codes.InvalidArgument, "mixed task origins")
	}
	return s.addTaskOnce(ctx, req)
}

func (s *NotesServer) AddAutomationTaskOnce(ctx context.Context, req *pb.AddTaskOnceRequest) (resp *pb.SuccessResponse, err error) {
	defer s.recordRPC(ctx, "AddAutomationTaskOnce", &err)
	if req.GetAutomationRuleId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "automation rule id required")
	}
	if req.GetReminderId() != 0 {
		return nil, status.Error(codes.InvalidArgument, "mixed task origins")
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
	origin := taskidentity.Origin{ReminderID: req.GetReminderId(), AutomationRuleID: req.GetAutomationRuleId()}
	err := store.AddTaskOnce(ctx, req.GetDate(), req.GetTaskText(), req.GetOperationId(), origin)
	if errors.Is(err, ErrOperationConflict) {
		return nil, status.Error(codes.AlreadyExists, "task operation already used with different input")
	}
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to add task")
	}
	return &pb.SuccessResponse{Success: true}, nil
}
