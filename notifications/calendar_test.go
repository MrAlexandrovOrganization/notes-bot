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
