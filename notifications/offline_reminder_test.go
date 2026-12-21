package notifications

import (
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "notes-bot/proto/notifications"
)

func TestOfflineReminderValidation(t *testing.T) {
	server := NewNotificationsServer(nil, &Config{})
	req := &pb.CreateReminderOnceRequest{
		Reminder: &pb.CreateReminderRequest{UserId: 31, Title: "Тест", ScheduleType: "daily", ScheduleParams: &pb.ScheduleParams{}},
	}
	for _, invalid := range []string{"", uuid.Nil.String(), "not-a-uuid"} {
		req.RequestId = invalid
		_, err := server.CreateReminderOnce(t.Context(), req)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
	for _, invalid := range []*timestamppb.Timestamp{nil, timestamppb.New(time.Now().Add(-time.Hour)), timestamppb.New(time.Now().AddDate(2, 0, 0))} {
		_, err := server.PostponeReminderUntil(t.Context(), &pb.PostponeReminderUntilRequest{UserId: 31, ReminderId: 9, PostponeUntil: invalid})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
}

func TestOfflineReminderConcurrentRetry(t *testing.T) {
	ctx := t.Context()
	pool := reminderScheduleTestPool(t)
	require.NoError(t, MigrateReminderSchedules(ctx, pool))
	server := NewNotificationsServer(pool, &Config{})
	request := &pb.CreateReminderOnceRequest{RequestId: uuid.NewString(), Reminder: &pb.CreateReminderRequest{
		UserId: 31, Title: "Встреча", ScheduleType: "weekly", CreateTask: true,
		ScheduleParams: &pb.ScheduleParams{Hour: 8, Minute: 5, TzOffset: 3,
			Extra: &pb.ScheduleParams_Weekly{Weekly: &pb.ScheduleParams_WeeklyExtra{Days: []int32{3, 0}}}},
	}}
	var wg sync.WaitGroup
	var responses [3]*pb.ReminderResponse
	var failures [3]error
	for i := range responses {
		wg.Go(func() { responses[i], failures[i] = server.CreateReminderOnce(ctx, request) })
	}
	wg.Wait()
	for i, response := range responses {
		require.NoError(t, failures[i])
		require.True(t, response.GetSuccess())
		require.True(t, proto.Equal(responses[0], response))
	}
	created := responses[0].Reminder
	require.Positive(t, created.Id)
	require.Equal(t, request.RequestId, created.RequestId)
	list, err := server.ListReminders(ctx, &pb.ListRemindersRequest{UserId: 31})
	require.NoError(t, err)
	require.Len(t, list.Reminders, 1)
	require.True(t, proto.Equal(created, list.Reminders[0]))

	changed := proto.CloneOf(request)
	changed.Reminder.ScheduleParams.Hour++
	_, err = server.CreateReminderOnce(ctx, changed)
	require.Equal(t, codes.AlreadyExists, status.Code(err))
	changed.Reminder.UserId++
	other, err := server.CreateReminderOnce(ctx, changed)
	require.NoError(t, err)
	require.NotEqual(t, created.Id, other.Reminder.Id)

	req := &pb.PostponeReminderUntilRequest{
		ReminderId: created.Id, UserId: created.UserId, ExpectedFireAt: created.NextFireAt,
		PostponeUntil: timestamppb.New(time.Now().Add(time.Hour).Truncate(time.Microsecond)),
	}
	for range 2 {
		postponed, err := server.PostponeReminderUntil(ctx, req)
		require.NoError(t, err)
		require.True(t, proto.Equal(req.PostponeUntil, postponed.Reminder.NextFireAt))
	}
	req.PostponeUntil = timestamppb.New(time.Now().Add(2 * time.Hour))
	_, err = server.PostponeReminderUntil(ctx, req)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	request.Reminder.ScheduleParams.GetWeekly().Days = []int32{0, 3}
	replayed, err := server.CreateReminderOnce(ctx, request)
	require.NoError(t, err)
	require.NotEqual(t, created.NextFireAt.AsTime(), replayed.Reminder.NextFireAt.AsTime())
	_, err = DeleteReminder(ctx, pool, created.Id, 31)
	require.NoError(t, err)
	_, err = server.PostponeReminderUntil(ctx, req)
	require.Equal(t, codes.NotFound, status.Code(err))
	replayed, err = server.CreateReminderOnce(ctx, request)
	require.NoError(t, err)
	require.False(t, replayed.Reminder.IsActive)
	require.Equal(t, created.Id, replayed.Reminder.Id)
}

func TestOfflineReminderFirstFire(t *testing.T) {
	ctx := t.Context()
	pool := reminderScheduleTestPool(t)
	require.NoError(t, MigrateReminderSchedules(ctx, pool))
	server := NewNotificationsServer(pool, &Config{})
	first := time.Now().UTC().Truncate(time.Minute).Add(-4 * 24 * time.Hour)
	request := &pb.CreateReminderOnceRequest{RequestId: uuid.NewString(), Reminder: &pb.CreateReminderRequest{
		UserId: 31, Title: "Вода", ScheduleType: "custom_days",
		ScheduleParams: &pb.ScheduleParams{Hour: int32(first.Hour()), Minute: int32(first.Minute()),
			Extra: &pb.ScheduleParams_CustomDays{CustomDays: &pb.ScheduleParams_CustomDaysExtra{IntervalDays: 3}}},
	}, FirstFireAt: timestamppb.New(first)}
	out, err := server.CreateReminderOnce(ctx, request)
	require.NoError(t, err)
	require.Equal(t, first.Add(6*24*time.Hour), out.Reminder.NextFireAt.AsTime())
	require.Equal(t, int32(3), out.Reminder.ScheduleParams.GetCustomDays().IntervalDays)
	update, err := server.UpdateReminder(ctx, &pb.UpdateReminderRequest{
		UserId: 31, ReminderId: out.Reminder.Id, Title: "Новое название", ScheduleType: "custom_days",
		ScheduleParams: request.Reminder.ScheduleParams, FirstFireAt: request.FirstFireAt,
	})
	require.NoError(t, err)
	require.Equal(t, request.RequestId, update.Reminder.RequestId)
	require.True(t, proto.Equal(out.Reminder.NextFireAt, update.Reminder.NextFireAt))
	replayed, err := server.CreateReminderOnce(ctx, request)
	require.NoError(t, err)
	require.Equal(t, "Новое название", replayed.Reminder.Title)

	request.RequestId = uuid.NewString()
	request.Reminder.ScheduleType = "once"
	request.FirstFireAt = nil
	request.Reminder.ScheduleParams.Extra = &pb.ScheduleParams_Once{Once: &pb.ScheduleParams_OnceExtra{Date: first.Format(time.DateOnly)}}
	_, err = server.CreateReminderOnce(ctx, request)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	count, err := CountActiveReminders(ctx, pool)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	request.Reminder.ScheduleParams.GetOnce().Date = first.AddDate(0, 0, 6).Format(time.DateOnly)
	out, err = server.CreateReminderOnce(ctx, request)
	require.NoError(t, err)
	require.NoError(t, UpdateNextFire(ctx, pool, out.Reminder.Id, out.Reminder.NextFireAt.AsTime(), nil))
	replayed, err = server.CreateReminderOnce(ctx, request)
	require.NoError(t, err)
	require.False(t, replayed.Reminder.IsActive)
	require.Equal(t, out.Reminder.Id, replayed.Reminder.Id)
}
