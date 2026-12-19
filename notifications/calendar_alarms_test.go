package notifications

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	pb "notes-bot/proto/notifications"
)

func TestCalendarAlarmHistoryAndForecast(t *testing.T) {
	ctx := t.Context()
	last := utc("2026-12-01 06:07")
	now := utc("2026-12-02 12:00")
	r := &Reminder{ID: 5, Title: "Вода", IsActive: true, NextFireAt: utc("2026-12-03 12:00"), ScheduleType: "daily"}
	got := alarmOccurrences(ctx, r, "", last, utc("2026-12-05 06:00"), now, 3)
	require.Len(t, got, 2)
	require.False(t, got[0].Fired)
	require.False(t, got[0].CreateTask)
	require.Equal(t, r.NextFireAt.Unix(), got[0].FireUnix)
	require.Equal(t, utc("2026-12-04 06:00").Unix(), got[1].FireUnix)
	r.IsActive = false
	require.Empty(t, alarmOccurrences(ctx, r, "", last.Add(time.Second), now, now, 3))
	r.IsActive = true
	r.ScheduleType = "custom_days"
	r.ScheduleParams = map[string]any{"interval_days": 3}
	got = alarmOccurrences(ctx, r, "", utc("2026-12-06 06:00"), utc("2026-12-12 06:00"), now, 3)
	require.Len(t, got, 2)
	require.Equal(t, utc("2026-12-06 06:00").Unix(), got[0].FireUnix)
	require.Equal(t, utc("2026-12-09 06:00").Unix(), got[1].FireUnix)
}

func TestCalendarAlarmWindowValidation(t *testing.T) {
	for _, window := range [][2]int64{{-1, 1}, {5, 5}, {2, 1}, {1, 42*86400 + 2}} {
		_, err := new(NotificationsServer).ListCalendarEvents(t.Context(), &pb.ListCalendarEventsRequest{UserId: 42, FromUnix: window[0], UntilUnix: window[1]})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
}

func TestCalendarAlarmStorage(t *testing.T) {
	ctx := t.Context()
	pool := reminderScheduleTestPool(t)
	require.NoError(t, MigrateReminderSchedules(ctx, pool))
	service := NewNotificationsServer(pool, &Config{})
	now := time.Now().UTC().Truncate(time.Second)
	past := now.Add(-time.Hour)
	r, err := CreateReminder(ctx, pool, 42, "Музей", "once", map[string]any{}, past, true)
	require.NoError(t, err)
	second := past.Add(10 * time.Minute)
	require.NoError(t, UpdateNextFire(ctx, pool, r.ID, past, &second))
	// A stale worker must not leave a second record for an already advanced reminder.
	require.NoError(t, UpdateNextFire(ctx, pool, r.ID, past, &second))
	require.NoError(t, UpdateNextFire(ctx, pool, r.ID, second, nil))
	_, err = CreateReminder(ctx, pool, 43, "Другой", "once", map[string]any{}, now.Add(time.Hour), false)
	require.NoError(t, err)
	future := now.Add(24 * time.Hour)
	_, err = CreateReminder(ctx, pool, 42, "Урок", "once", map[string]any{}, future, false)
	require.NoError(t, err)
	request := &pb.ListCalendarEventsRequest{UserId: 42, FromUnix: past.Unix(), UntilUnix: future.Add(time.Second).Unix()}
	out, err := service.ListCalendarEvents(ctx, request)
	require.NoError(t, err)
	require.Len(t, out.Alarms, 3)
	require.True(t, out.Alarms[1].Fired)
	require.True(t, out.Alarms[0].Fired)
	require.True(t, out.Alarms[0].CreateTask)
	require.Greater(t, out.Alarms[0].FireUnix, past.Unix())
	require.Equal(t, "Урок", out.Alarms[2].Title)
	require.Empty(t, out.Alarms[2].EventId)
	require.Equal(t, future.Unix(), out.Alarms[2].FireUnix)
}
