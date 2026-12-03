package main

import (
	"context"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"notes-bot/internal/automations"
	automationpb "notes-bot/proto/automation/v1"
	notespb "notes-bot/proto/notes"
	notifpb "notes-bot/proto/notifications"
)

type workflowTasks struct{ core notespb.NotesServiceClient }

func (a workflowTasks) TaskStatus(ctx context.Context, date, id, text string) (automationpb.TaskStatus, error) {
	return a.matchingStatus(ctx, date, func(task *notespb.Task) bool {
		if id != "" {
			return task.GetId() == id
		}
		return task.GetText() == text
	})
}

func (a workflowTasks) ReminderTaskStatus(ctx context.Context, date string, reminderID int64) (automationpb.TaskStatus, error) {
	return a.matchingStatus(ctx, date, func(task *notespb.Task) bool {
		originalDay := task.GetGeneratedTaskDate()
		return task.GetReminderId() == reminderID && (originalDay == "" || originalDay == date)
	})
}

func (a workflowTasks) matchingStatus(ctx context.Context, date string, matches func(*notespb.Task) bool) (automationpb.TaskStatus, error) {
	tasks, err := a.core.GetTasks(ctx, &notespb.DateRequest{Date: date, FailOnReadError: true})
	if err != nil {
		return automationpb.TaskStatus_TASK_STATUS_UNSPECIFIED, err
	}
	var match *notespb.Task
	for _, task := range tasks.GetTasks() {
		if task == nil || !matches(task) {
			continue
		}
		if match != nil {
			return automationpb.TaskStatus_TASK_STATUS_UNSPECIFIED, status.Error(codes.FailedPrecondition, "task reference is ambiguous")
		}
		match = task
	}
	if match == nil {
		return automationpb.TaskStatus_TASK_STATUS_UNSPECIFIED, nil
	}
	switch match.GetState() {
	case notespb.TaskState_TASK_STATE_PENDING:
		return automationpb.TaskStatus_TASK_STATUS_PENDING, nil
	case notespb.TaskState_TASK_STATE_COMPLETED:
		return automationpb.TaskStatus_TASK_STATUS_COMPLETED, nil
	case notespb.TaskState_TASK_STATE_INCOMPLETE:
		return automationpb.TaskStatus_TASK_STATUS_REJECTED, nil
	default:
		return automationpb.TaskStatus_TASK_STATUS_UNSPECIFIED, nil
	}
}

func (a workflowTasks) CreateTask(ctx context.Context, date, title, taskID, requestID string) error {
	result, err := a.core.AddTaskOnce(ctx, &notespb.AddTaskOnceRequest{
		Date: date, TaskText: title, TaskId: taskID, OperationId: requestID,
	})
	if err == nil && !result.GetSuccess() {
		return status.Error(codes.Unavailable, "task creation did not complete")
	}
	return err
}

type workflowReminders struct {
	service notifpb.NotificationsServiceServer
}

func (a workflowReminders) CreateReminder(ctx context.Context, userID int64, title string, fireAt time.Time, createTask bool, requestID string) (int64, error) {
	result, err := a.service.ScheduleReminderOnce(ctx, &notifpb.ScheduleReminderOnceRequest{
		UserId: userID, Title: title, FireAt: timestamppb.New(fireAt), CreateTask: createTask, RequestId: requestID,
	})
	if err != nil {
		return 0, err
	}
	if !result.GetSuccess() || result.GetReminder().GetId() <= 0 {
		return 0, status.Error(codes.Unavailable, "reminder creation did not complete")
	}
	return result.GetReminder().GetId(), nil
}

func pollWorkflowLocation(ctx context.Context, workflows *automations.WorkflowServer) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		pollCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		err := workflows.PollLocation(pollCtx)
		cancel()
		if err != nil && ctx.Err() == nil {
			logger.Warn("workflow place event polling failed; cursor retained")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
