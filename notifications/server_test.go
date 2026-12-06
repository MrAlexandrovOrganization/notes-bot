package notifications

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pb "notes-bot/proto/notifications"
)

func TestReminderToProto_Nil(t *testing.T) {
	result := reminderToProto(nil)
	require.NotNil(t, result)
	assert.Equal(t, int64(0), result.Id)
	assert.Nil(t, result.NextFireAt)
}

func TestReminderToProto_ValidReminder(t *testing.T) {
	now := time.Now().UTC()
	r := &Reminder{
		ID:           42,
		UserID:       7,
		Title:        "Test",
		ScheduleType: "daily",
		NextFireAt:   now,
		IsActive:     true,
		CreateTask:   true,
	}
	result := reminderToProto(r)
	require.NotNil(t, result)
	assert.Equal(t, int64(42), result.Id)
	assert.Equal(t, int64(7), result.UserId)
	assert.Equal(t, "Test", result.Title)
	assert.Equal(t, "daily", result.ScheduleType)
	assert.True(t, result.IsActive)
	assert.True(t, result.CreateTask)
	assert.Equal(t, now.Unix(), result.NextFireAt.AsTime().Unix())
}

func TestScheduleParamsToMap_Nil(t *testing.T) {
	result := scheduleParamsToMap(nil)
	assert.Equal(t, map[string]any{}, result)
}

func TestScheduleParamsFromMap(t *testing.T) {
	sp := scheduleParamsFromMap(map[string]any{
		"hour": float64(8), "minute": float64(25), "tz_offset": float64(3),
		"days": []any{float64(1), float64(4)},
	})
	assert.EqualValues(t, 8, sp.Hour)
	assert.EqualValues(t, 25, sp.Minute)
	assert.EqualValues(t, 3, sp.TzOffset)
	assert.EqualValues(t, []int32{1, 4}, sp.GetWeekly().GetDays())
}

func TestScheduleParamsToMap_Daily(t *testing.T) {
	sp := &pb.ScheduleParams{
		Hour:     9,
		Minute:   30,
		TzOffset: 3,
	}
	result := scheduleParamsToMap(sp)
	assert.Equal(t, 9, result["hour"])
	assert.Equal(t, 30, result["minute"])
	assert.Equal(t, 3, result["tz_offset"])
}

func TestScheduleParamsToMap_Weekly(t *testing.T) {
	sp := &pb.ScheduleParams{
		Hour:   8,
		Minute: 0,
		Extra: &pb.ScheduleParams_Weekly{
			Weekly: &pb.ScheduleParams_WeeklyExtra{Days: []int32{0, 2, 4}},
		},
	}
	result := scheduleParamsToMap(sp)
	days, ok := result["days"].([]int)
	require.True(t, ok)
	assert.Equal(t, []int{0, 2, 4}, days)
}

func TestScheduleParamsToMap_Monthly(t *testing.T) {
	sp := &pb.ScheduleParams{
		Hour:   10,
		Minute: 0,
		Extra: &pb.ScheduleParams_Monthly{
			Monthly: &pb.ScheduleParams_MonthlyExtra{DayOfMonth: 25},
		},
	}
	result := scheduleParamsToMap(sp)
	assert.Equal(t, 25, result["day_of_month"])
}

func TestScheduleParamsToMap_Yearly(t *testing.T) {
	sp := &pb.ScheduleParams{
		Hour:   9,
		Minute: 0,
		Extra: &pb.ScheduleParams_Yearly{
			Yearly: &pb.ScheduleParams_YearlyExtra{Month: 3, Day: 8},
		},
	}
	result := scheduleParamsToMap(sp)
	assert.Equal(t, 3, result["month"])
	assert.Equal(t, 8, result["day"])
}

func TestScheduleParamsToMap_Once(t *testing.T) {
	sp := &pb.ScheduleParams{
		Hour:   14,
		Minute: 30,
		Extra: &pb.ScheduleParams_Once{
			Once: &pb.ScheduleParams_OnceExtra{Date: "2025-12-25"},
		},
	}
	result := scheduleParamsToMap(sp)
	assert.Equal(t, "2025-12-25", result["date"])
}

func TestScheduleParamsToMap_CustomDays(t *testing.T) {
	sp := &pb.ScheduleParams{
		Hour:   7,
		Minute: 0,
		Extra: &pb.ScheduleParams_CustomDays{
			CustomDays: &pb.ScheduleParams_CustomDaysExtra{IntervalDays: 3},
		},
	}
	result := scheduleParamsToMap(sp)
	assert.Equal(t, 3, result["interval_days"])
}

func TestParamInt_Float64(t *testing.T) {
	assert.Equal(t, 9, paramInt(map[string]any{"hour": float64(9)}, "hour", 0))
}

func TestParamInt_MissingKey(t *testing.T) {
	assert.Equal(t, 0, paramInt(map[string]any{}, "hour", 0))
}

func TestScanReminder_ErrNoRows_ReturnsError(t *testing.T) {
	// scanReminder should return an error (not nil,nil) on ErrNoRows
	// to prevent nil-deref in reminderToProto.
	_, err := scanReminder(t.Context(), &errScanner{err: pgx.ErrNoRows})
	assert.Error(t, err)
}

func TestScanReminder_GenericError_ReturnsWrappedError(t *testing.T) {
	_, err := scanReminder(t.Context(), &errScanner{err: assert.AnError})
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "scan:")
}

// errScanner is a test rowScanner that always returns a fixed error.
type errScanner struct{ err error }

func (s *errScanner) Scan(dest ...any) error { return s.err }
