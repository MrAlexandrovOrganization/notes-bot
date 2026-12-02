package notifications

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestForecastUsesTheLogicalNotesDay(t *testing.T) {
	const day = "02-Dec-2026"
	start, end, err := forecastDay(day, 3, 7)
	require.NoError(t, err)
	require.True(t, start.Equal(utc("2026-12-02 04:00")))
	require.True(t, end.Equal(utc("2026-12-03 04:00")))
	r := &Reminder{IsActive: true, CreateTask: true, Title: "Pay", ScheduleType: "once", NextFireAt: start}
	require.Len(t, forecastReminderFires(t.Context(), r, start, end, 3), 1)
	r.NextFireAt = end
	require.Empty(t, forecastReminderFires(t.Context(), r, start, end, 3))
	r.NextFireAt = start.Add(-time.Microsecond)
	require.Empty(t, forecastReminderFires(t.Context(), r, start, end, 3))
	r.NextFireAt = start
	r.IsActive = false
	require.Empty(t, forecastReminderFires(t.Context(), r, start, end, 3))
	r.IsActive, r.CreateTask = true, false
	require.Empty(t, forecastReminderFires(t.Context(), r, start, end, 3))
	r.CreateTask, r.Title = true, "Untrackable\nlegacy title"
	require.Empty(t, forecastReminderFires(t.Context(), r, start, end, 3))
	_, _, err = forecastDay("2026-12-02", 3, 7)
	require.Error(t, err)
}

func TestForecastHonorsRecurrencesAndPostponement(t *testing.T) {
	for _, test := range []struct {
		name, schedule, first, day string
		params                     map[string]any
		fires                      []string
	}{
		{
			name: "future daily task", schedule: "daily", first: "2026-12-02 06:00", day: "09-Dec-2026",
			fires: []string{"2026-12-09 06:00"},
		},
		{
			name: "postponement replaces the earlier occurrence", schedule: "daily", first: "2026-12-03 12:00", day: "02-Dec-2026",
		},
		{
			name: "two firings in a day after moving the first", schedule: "daily", first: "2026-12-02 05:00", day: "02-Dec-2026",
			fires: []string{"2026-12-02 05:00", "2026-12-02 06:00"},
		},
		{
			name: "early local time belongs to previous logical day", schedule: "daily", first: "2026-12-01 02:00", day: "02-Dec-2026",
			params: map[string]any{"hour": 5}, fires: []string{"2026-12-03 02:00"},
		},
		{
			name: "weekly Sunday", schedule: "weekly", first: "2026-12-06 06:00", day: "13-Dec-2026",
			params: map[string]any{"days": []int{6}}, fires: []string{"2026-12-13 06:00"},
		},
		{
			name: "monthly skips a short month", schedule: "monthly", first: "2026-10-31 06:00", day: "30-Nov-2026",
			params: map[string]any{"day_of_month": 31},
		},
		{
			name: "yearly leap day", schedule: "yearly", first: "2024-02-29 06:00", day: "29-Feb-2028",
			params: map[string]any{"month": 2, "day": 29}, fires: []string{"2028-02-29 06:00"},
		},
		{
			name: "custom interval anchored to postponed time", schedule: "custom_days", first: "2026-12-03 12:00", day: "12-Dec-2026",
			params: map[string]any{"interval_days": 3}, fires: []string{"2026-12-12 06:00"},
		},
		{
			name: "custom interval off phase", schedule: "custom_days", first: "2026-12-03 12:00", day: "11-Dec-2026",
			params: map[string]any{"interval_days": 3},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			start, end, err := forecastDay(test.day, 3, 7)
			require.NoError(t, err)
			got := forecastReminderFires(t.Context(), &Reminder{
				IsActive: true, CreateTask: true, Title: "Pay", ScheduleType: test.schedule,
				ScheduleParams: test.params, NextFireAt: utc(test.first),
			}, start, end, 3)
			require.Len(t, got, len(test.fires))
			for i, expected := range test.fires {
				require.True(t, got[i].Equal(utc(expected)), "got %s, expected %s", got[i], expected)
			}
		})
	}
}
