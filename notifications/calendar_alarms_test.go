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
	require.Equal(t, past.Unix(), out.Alarms[0].FireUnix)
	require.Equal(t, second.Unix(), out.Alarms[1].FireUnix)
	require.Equal(t, "Урок", out.Alarms[2].Title)
	require.Empty(t, out.Alarms[2].EventId)
	require.Equal(t, future.Unix(), out.Alarms[2].FireUnix)
}

func TestCalendarDelayedHistoryMigration(t *testing.T) {
	ctx := t.Context()
	pool := reminderScheduleTestPool(t)
	require.NoError(t, EnsureSchema(ctx, pool))
	// All processed at 23:19 UTC+3. Only the completed one-shot still
	// holds its exact due timestamp, here on the previous calendar day.
	_, err := pool.Exec(ctx, `
		INSERT INTO reminders(user_id, title, schedule_type, schedule_params,
		                      next_fire_at, last_fired_at, created_at, is_active)
		SELECT 42, name, kind, params::jsonb, due::timestamptz,
		       '2026-12-20 23:19+03', '2026-12-01 10:00+03', active
		FROM (VALUES
			('once','once','{}','2026-12-19 23:55+03',false),
			('daily','daily','{"hour":11,"minute":30,"tz_offset":3}','2026-12-21 11:30+03',true),
			('monthly','monthly','{"hour":15,"minute":0,"day_of_month":20,"tz_offset":3}','2027-01-20 15:00+03',true),
			('edited','daily','{"hour":8,"minute":0,"tz_offset":3}','2026-12-21 09:00+03',true),
			('unknown','weekly','{}','2026-12-27 15:00+03',true)
		) t(name,kind,params,due,active)`)
	require.NoError(t, err)
	require.NoError(t, MigrateReminderSchedules(ctx, pool))
	require.NoError(t, MigrateReminderSchedules(ctx, pool))
	service := NewNotificationsServer(pool, &Config{TimezoneOffsetHours: 3})
	start := utc("2026-12-19 21:00")
	previous, err := service.calendarAlarms(ctx, 42, start.Add(-24*time.Hour), start)
	require.NoError(t, err)
	require.Len(t, previous, 1)
	require.Equal(t, utc("2026-12-19 20:55").Unix(), previous[0].FireUnix)
	rows, err := service.calendarAlarms(ctx, 42, start, start.Add(24*time.Hour))
	require.NoError(t, err)
	got := map[string]int64{}
	for _, row := range rows {
		if row.Fired {
			got[row.Title] = row.FireUnix
		}
	}
	require.Equal(t, map[string]int64{
		"daily": utc("2026-12-20 08:30").Unix(), "monthly": utc("2026-12-20 12:00").Unix(),
		"edited": utc("2026-12-20 20:19").Unix(), "unknown": utc("2026-12-20 20:19").Unix(),
	}, got)
	var intact int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM calendar_firings
		WHERE fired_at = '2026-12-20 23:19+03'`).Scan(&intact))
	require.Equal(t, 5, intact)
}
