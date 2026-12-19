package notifications

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	pb "notes-bot/proto/notifications"
)

func TestCalendarValidation(t *testing.T) {
	e := &pb.CalendarEvent{Id: uuid.NewString(), Title: "План", StartUnix: 10, EndUnix: 20, ReminderMinutes: -1}
	require.True(t, validCalendarEvent(e))
	for _, change := range []func(*pb.CalendarEvent){
		func(v *pb.CalendarEvent) { v.EndUnix = v.StartUnix },
		func(v *pb.CalendarEvent) { v.Title = " " },
		func(v *pb.CalendarEvent) { v.ReminderMinutes = -2 },
		func(v *pb.CalendarEvent) { v.TaskId = uuid.NewString() },
		func(v *pb.CalendarEvent) { v.Id = "invalid" },
	} {
		v := proto.Clone(e).(*pb.CalendarEvent)
		change(v)
		require.False(t, validCalendarEvent(v))
	}
}

func TestCalendarAlarmLifecycle(t *testing.T) {
	ctx := t.Context()
	pool := reminderScheduleTestPool(t)
	require.NoError(t, MigrateReminderSchedules(ctx, pool))
	require.NoError(t, CheckReminderSchedules(ctx, pool))
	service := NewNotificationsServer(pool, &Config{})
	start := time.Now().UTC().Truncate(24 * time.Hour).Add(47*time.Hour + 30*time.Minute)
	e := &pb.CalendarEvent{Id: uuid.NewString(), Title: "В парк", Category: "Отдых", StartUnix: start.Unix(), EndUnix: start.Add(time.Hour).Unix(), ReminderMinutes: 15, TaskId: uuid.NewString(), TaskDate: "15-Dec-2026"}
	save := func(event *pb.CalendarEvent) (*pb.CalendarEvent, error) {
		return service.SaveCalendarEvent(ctx, &pb.SaveCalendarEventRequest{UserId: 42, Event: event})
	}
	first, err := save(e)
	require.NoError(t, err)
	require.EqualValues(t, 1, first.Version)
	require.NoError(t, MigrateReminderSchedules(ctx, pool))
	_, err = save(e)
	require.Equal(t, codes.Aborted, status.Code(err))
	first.StartUnix += 86400
	first.EndUnix += 86400
	moved, err := save(first)
	require.NoError(t, err)
	require.EqualValues(t, 2, moved.Version)
	_, err = save(first)
	require.Equal(t, codes.Aborted, status.Code(err))
	_, err = service.DeleteCalendarEvent(ctx, &pb.DeleteCalendarEventRequest{UserId: 43, Id: e.Id, Version: moved.Version})
	require.Equal(t, codes.Aborted, status.Code(err))
	list, err := service.ListCalendarEvents(ctx, &pb.ListCalendarEventsRequest{UserId: 42})
	require.NoError(t, err)
	require.Len(t, list.Events, 1)
	require.True(t, proto.Equal(moved, list.Events[0]))
	require.Empty(t, list.Alarms)
	window := &pb.ListCalendarEventsRequest{UserId: 42, FromUnix: e.StartUnix - 3600, UntilUnix: moved.EndUnix}
	list, err = service.ListCalendarEvents(ctx, window)
	require.NoError(t, err)
	require.Len(t, list.Alarms, 1)
	require.Equal(t, e.Id, list.Alarms[0].EventId)
	require.Equal(t, moved.StartUnix-900, list.Alarms[0].FireUnix)
	alarms, err := ListReminders(ctx, pool, 42)
	require.NoError(t, err)
	require.Len(t, alarms, 1)
	require.False(t, alarms[0].CreateTask)
	require.Equal(t, moved.StartUnix-900, alarms[0].NextFireAt.Unix())
	_, err = service.DeleteCalendarEvent(ctx, &pb.DeleteCalendarEventRequest{UserId: 42, Id: e.Id, Version: moved.Version})
	require.NoError(t, err)
	alarms, err = ListReminders(ctx, pool, 42)
	require.NoError(t, err)
	require.Empty(t, alarms)
}

func TestCalendarCreatesOneIndependentTask(t *testing.T) {
	ctx := t.Context()
	pool := reminderScheduleTestPool(t)
	require.NoError(t, MigrateReminderSchedules(ctx, pool))
	service := NewNotificationsServer(pool, &Config{CalendarOwner: 42})
	start := time.Date(2030, 1, 1, 22, 0, 0, 0, time.UTC)
	req := &pb.SaveCalendarEventRequest{UserId: 42, CreateTask: true, Event: &pb.CalendarEvent{
		Id: uuid.NewString(), Title: "Проверка", StartUnix: start.Unix(), EndUnix: start.Add(time.Hour).Unix(), ReminderMinutes: 15, TzOffset: 3,
	}}
	saved, err := service.SaveCalendarEvent(ctx, req)
	require.NoError(t, err)
	require.Equal(t, "02-Jan-2030", saved.TaskDate)
	require.NotEmpty(t, saved.TaskId)
	_, err = service.SaveCalendarEvent(ctx, req)
	require.Equal(t, codes.Aborted, status.Code(err))
	alarms, err := ListReminders(ctx, pool, 42)
	require.NoError(t, err)
	require.Len(t, alarms, 1)
	require.False(t, alarms[0].CreateTask)
	saved.StartUnix += 86400
	saved.EndUnix += 86400
	moved, err := service.SaveCalendarEvent(ctx, &pb.SaveCalendarEventRequest{UserId: 42, Event: saved})
	require.NoError(t, err)
	require.Equal(t, saved.TaskId, moved.TaskId)
	require.Equal(t, saved.TaskDate, moved.TaskDate)
	q := service.CalendarTaskQueue()
	other, err := q.ClaimTask(ctx, 43)
	require.NoError(t, err)
	require.Nil(t, other)
	job, err := q.ClaimTask(ctx, 42)
	require.NoError(t, err)
	require.NotNil(t, job)
	require.Equal(t, saved.TaskId, job.TaskID)
	require.Equal(t, saved.TaskDate, job.Date)
	require.Equal(t, saved.Title, job.Text)
	require.Error(t, q.CompleteTask(ctx, 42, job.ID, "wrong", true))
	require.NoError(t, q.CompleteTask(ctx, 42, job.ID, job.LeaseToken, true))
	duplicate, err := q.ClaimTask(ctx, 42)
	require.NoError(t, err)
	require.Nil(t, duplicate)
}
