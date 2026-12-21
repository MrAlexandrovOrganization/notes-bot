package clients

import (
	"context"
	"fmt"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"notes-bot/internal/grpcutil"
	geopb "notes-bot/proto/georeminders/v1"
	pb "notes-bot/proto/notifications"
)

type ReminderInfo struct {
	ID             int64
	RequestID      string `json:"client_id,omitempty"`
	UserID         int64
	Title          string
	ScheduleType   string
	NextFireAt     time.Time
	IsActive       bool
	CreateTask     bool
	ScheduleParams *pb.ScheduleParams
}

type PlannedReminderTask struct {
	ReminderID int64
	Title      string
	FireAt     time.Time
	TaskID     string
}

type ReminderTaskForecast interface {
	ListPlannedReminderTasks(ctx context.Context, user int64, date string) ([]PlannedReminderTask, error)
}

func (c *NotificationsClient) ListPlannedReminderTasks(ctx context.Context, user int64, date string) ([]PlannedReminderTask, error) {
	response, err := c.stub.ListPlannedReminderTasks(ctx, &pb.ListPlannedReminderTasksRequest{UserId: user, Date: date})
	if err != nil {
		return nil, err
	}
	out := make([]PlannedReminderTask, 0, len(response.GetTasks()))
	for _, task := range response.GetTasks() {
		out = append(out, PlannedReminderTask{
			ReminderID: task.GetReminderId(), Title: task.GetTitle(), FireAt: task.GetFireAt().AsTime(), TaskID: task.GetTaskId(),
		})
	}
	return out, nil
}

// PendingReminderTasks keeps the earliest pending occurrence of each reminder
// on the selected day. A date-scoped rule applies to all its tasks on that day.
func PendingReminderTasks(tasks []*Task, planned []PlannedReminderTask) []PlannedReminderTask {
	actual := make(map[string]bool, len(tasks))
	for _, task := range tasks {
		if task != nil && task.ID != "" {
			actual[task.ID] = true
		}
	}
	seen := make(map[int64]bool, len(planned))
	pending := make([]PlannedReminderTask, 0, len(planned))
	for _, task := range planned {
		if !actual[task.TaskID] && !seen[task.ReminderID] {
			pending = append(pending, task)
			seen[task.ReminderID] = true
		}
	}
	return pending
}

type NotificationsClient struct {
	conn *grpc.ClientConn
	stub pb.NotificationsServiceClient
}

func NewNotificationsClient(host, port string) (*NotificationsClient, error) {
	conn, err := grpcutil.Dial(host, port)
	if err != nil {
		return nil, fmt.Errorf("dial notifications: %w", err)
	}
	return &NotificationsClient{conn: conn, stub: pb.NewNotificationsServiceClient(conn)}, nil
}

func (c *NotificationsClient) Close() {
	c.conn.Close()
}

func (c *NotificationsClient) Calendar() pb.NotificationsServiceClient {
	return c.stub
}

func (c *NotificationsClient) Geo() geopb.GeoRemindersServiceClient {
	return geopb.NewGeoRemindersServiceClient(c.conn)
}

func isUnavailable(err error) bool {
	if st, ok := status.FromError(err); ok {
		code := st.Code()
		return code == codes.Unavailable || code == codes.DeadlineExceeded
	}
	return false
}

func (c *NotificationsClient) CreateReminder(ctx context.Context,
	userID int64, title, scheduleType string, scheduleParams *pb.ScheduleParams, createTask bool,
) (*ReminderInfo, error) {
	resp, err := c.stub.CreateReminder(ctx, &pb.CreateReminderRequest{
		UserId:         userID,
		Title:          title,
		ScheduleType:   scheduleType,
		ScheduleParams: scheduleParams,
		CreateTask:     createTask,
	})
	if err != nil {
		if isUnavailable(err) {
			return nil, errUnavailable("notifications")
		}
		return nil, err
	}
	if !resp.Success {
		return nil, nil
	}
	return protoToReminderInfo(resp.Reminder), nil
}

func (c *NotificationsClient) CreateReminderOnce(ctx context.Context, req *pb.CreateReminderOnceRequest) (*ReminderInfo, error) {
	return savedReminder(c.stub.CreateReminderOnce(ctx, req))
}

func (c *NotificationsClient) UpdateReminder(ctx context.Context, req *pb.UpdateReminderRequest) (*ReminderInfo, error) {
	return savedReminder(c.stub.UpdateReminder(ctx, req))
}

func (c *NotificationsClient) PostponeReminderUntil(ctx context.Context, req *pb.PostponeReminderUntilRequest) (*ReminderInfo, error) {
	return savedReminder(c.stub.PostponeReminderUntil(ctx, req))
}

func savedReminder(resp *pb.ReminderResponse, err error) (*ReminderInfo, error) {
	if err != nil {
		if isUnavailable(err) {
			return nil, errUnavailable("notifications")
		}
		return nil, err
	}
	if !resp.GetSuccess() || resp.GetReminder().GetId() <= 0 {
		return nil, errUnavailable("notifications")
	}
	return protoToReminderInfo(resp.Reminder), nil
}

func (c *NotificationsClient) ListReminders(ctx context.Context, userID int64) ([]*ReminderInfo, error) {
	resp, err := c.stub.ListReminders(ctx, &pb.ListRemindersRequest{UserId: userID})
	if err != nil {
		if isUnavailable(err) {
			return nil, errUnavailable("notifications")
		}
		return nil, err
	}
	result := make([]*ReminderInfo, len(resp.Reminders))
	for i, r := range resp.Reminders {
		result[i] = protoToReminderInfo(r)
	}
	return result, nil
}

func (c *NotificationsClient) GetReminder(ctx context.Context, reminderID, userID int64) (*ReminderInfo, error) {
	resp, err := c.stub.GetReminder(ctx, &pb.GetReminderRequest{
		ReminderId: reminderID,
		UserId:     userID,
	})
	if err != nil {
		if isUnavailable(err) {
			return nil, errUnavailable("notifications")
		}
		return nil, err
	}
	if !resp.Success {
		return nil, nil
	}
	return protoToReminderInfo(resp.Reminder), nil
}

func (c *NotificationsClient) DeleteReminder(ctx context.Context, reminderID, userID int64) (bool, error) {
	resp, err := c.stub.DeleteReminder(ctx, &pb.DeleteReminderRequest{
		ReminderId: reminderID,
		UserId:     userID,
	})
	if err != nil {
		if isUnavailable(err) {
			return false, errUnavailable("notifications")
		}
		return false, err
	}
	return resp.Success, nil
}

func (c *NotificationsClient) PostponeReminder(ctx context.Context,
	reminderID, userID int64, postponeMinutes int32,
) (*ReminderInfo, error) {
	resp, err := c.stub.PostponeReminder(ctx, &pb.PostponeReminderRequest{
		ReminderId:      reminderID,
		UserId:          userID,
		PostponeMinutes: postponeMinutes,
	})
	if err != nil {
		if isUnavailable(err) {
			return nil, errUnavailable("notifications")
		}
		return nil, err
	}
	if !resp.Success {
		return nil, nil
	}
	return protoToReminderInfo(resp.Reminder), nil
}

func protoToReminderInfo(r *pb.Reminder) *ReminderInfo {
	if r == nil {
		return nil
	}
	var nextFireAt time.Time
	if r.NextFireAt != nil {
		nextFireAt = r.NextFireAt.AsTime()
	}
	return &ReminderInfo{
		ID:             r.Id,
		RequestID:      r.RequestId,
		UserID:         r.UserId,
		Title:          r.Title,
		ScheduleType:   r.ScheduleType,
		NextFireAt:     nextFireAt,
		IsActive:       r.IsActive,
		CreateTask:     r.CreateTask,
		ScheduleParams: r.ScheduleParams,
	}
}
