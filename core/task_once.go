package core

import (
	"context"
	"errors"
	"strconv"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"notes-bot/core/features"
	"notes-bot/internal/taskidentity"
	pb "notes-bot/proto/notes"
)

type idempotentTaskStore interface {
	AddTaskOnce(ctx context.Context, date, text, operationID string, identity taskidentity.Identity) error
}

var errTaskIDExists = errors.New("task id already exists in daily note")

func (r *realTaskStore) AddTaskOnce(ctx context.Context, date, text, operationID string, identity taskidentity.Identity) error {
	kind := "task\x00"
	line := text
	switch {
	case identity.ReminderID > 0:
		kind = "reminder-task\x00" + strconv.FormatInt(identity.ReminderID, 10) + "\x00"
		identity.ID = taskidentity.ReminderTaskID(operationID)
		identity.GeneratedTaskDate = date
	case identity.AutomationRuleID > 0:
		kind = "automation-task\x00" + strconv.FormatInt(identity.AutomationRuleID, 10) + "\x00"
		identity.ID = taskidentity.AutomationTaskID(operationID)
		identity.GeneratedTaskDate = date
	case identity.ID != "":
		kind = "identified-task\x00" + identity.ID + "\x00"
	}
	if identity.ID != "" {
		line = taskidentity.WithTaskIdentity(text, identity)
	}
	return (&realNoteStore{}).applyDailyOperation(ctx, date, text, operationID, kind, func(path, content string) (string, error) {
		if err := recoverTaskIntent(ctx, path); err != nil {
			return "", err
		}
		if identity.ID != "" {
			for _, task := range features.ParseTasks(ctx, content) {
				if task.ID == identity.ID {
					return "", errTaskIDExists
				}
			}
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
	if !taskidentity.ValidTitle(req.GetTaskText()) {
		return nil, status.Error(codes.InvalidArgument, "invalid task text")
	}
	if req.GetReminderId() < 0 {
		return nil, status.Error(codes.InvalidArgument, "invalid reminder id")
	}
	if taskID := req.GetTaskId(); taskID != "" {
		id, err := uuid.Parse(taskID)
		if err != nil || id == uuid.Nil || id.String() != taskID {
			return nil, status.Error(codes.InvalidArgument, "task id must be a canonical UUID")
		}
		if req.GetReminderId() != 0 || req.GetAutomationRuleId() != 0 {
			return nil, status.Error(codes.InvalidArgument, "task id is incompatible with a source id")
		}
	}
	store, ok := s.tasks.(idempotentTaskStore)
	if !ok {
		return nil, status.Error(codes.FailedPrecondition, "task store does not support idempotent creation")
	}
	identity := taskidentity.Identity{ID: req.GetTaskId(), Origin: taskidentity.Origin{
		ReminderID: req.GetReminderId(), AutomationRuleID: req.GetAutomationRuleId(),
	}}
	err := store.AddTaskOnce(ctx, req.GetDate(), req.GetTaskText(), req.GetOperationId(), identity)
	if errors.Is(err, errInvalidAppend) {
		return nil, status.Error(codes.InvalidArgument, errInvalidAppend.Error())
	}
	if errors.Is(err, ErrOperationConflict) {
		return nil, status.Error(codes.AlreadyExists, "task operation already used with different input")
	}
	if errors.Is(err, errTaskIDExists) {
		return nil, status.Error(codes.AlreadyExists, errTaskIDExists.Error())
	}
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to add task")
	}
	return &pb.SuccessResponse{Success: true}, nil
}
