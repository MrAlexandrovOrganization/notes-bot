package notifications

import (
	"context"
	"sort"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"notes-bot/internal/taskidentity"
	"notes-bot/internal/timeutil"
	pb "notes-bot/proto/notifications"
)

func forecastDay(date string, timezoneOffset, startHour int) (time.Time, time.Time, error) {
	const layout = "02-Jan-2006"
	day, err := time.ParseInLocation(layout, date, timeutil.FixedZone(timezoneOffset))
	if err != nil || day.Year() <= 0 || day.Format(layout) != date {
		return time.Time{}, time.Time{}, status.Error(codes.InvalidArgument, "invalid Notes day")
	}
	start := day.Add(time.Duration(startHour) * time.Hour)
	return start, start.AddDate(0, 0, 1), nil
}

func forecastReminderFires(ctx context.Context, r *Reminder, start, end time.Time, tzOffset int) []time.Time {
	if !r.CreateTask || !taskidentity.ValidTitle(r.Title) {
		return nil
	}
	return scheduleFires(ctx, r, start, end, tzOffset)
}

// scheduleFires projects one 24-hour window from the actual next firing,
// including postponements. It is shared by task forecasts and the calendar.
func scheduleFires(ctx context.Context, r *Reminder, start, end time.Time, tzOffset int) []time.Time {
	first := r.NextFireAt
	if !r.IsActive || first.IsZero() || !first.Before(end) {
		return nil
	}
	var result []time.Time
	if !first.Before(start) {
		result = append(result, first)
	}
	if r.ScheduleType == "custom_days" {
		// The first repeat is computed relative to the stored firing, which
		// may have been postponed. After that the intervals retain their phase.
		interval := paramInt(r.ScheduleParams, "interval_days", 1)
		if interval <= 0 || interval > 1<<31-1 {
			return result
		}
		next := ComputeNextFire(ctx, r.ScheduleType, r.ScheduleParams, first, tzOffset)
		if next == nil || !next.After(first) {
			return result
		}
		if next.Before(start) {
			step := int64(interval) * 86400
			steps := (start.Unix() - next.Unix() + step - 1) / step
			projected := time.Unix(next.Unix()+steps*step, 0).UTC()
			next = &projected
		}
		if !next.Before(start) && next.Before(end) {
			result = append(result, *next)
		}
		return result
	}
	after := first
	if beforeDay := start.Add(-time.Nanosecond); after.Before(beforeDay) {
		after = beforeDay
	}
	next := ComputeNextFire(ctx, r.ScheduleType, r.ScheduleParams, after, tzOffset)
	if next != nil && next.Before(end) {
		result = append(result, *next)
	}
	return result
}

func (s *NotificationsServer) ListPlannedReminderTasks(ctx context.Context, req *pb.ListPlannedReminderTasksRequest) (_ *pb.ListPlannedReminderTasksResponse, err error) {
	defer s.recordRPC(ctx, "ListPlannedReminderTasks", &err)
	if req.GetUserId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "reminder owner is required")
	}
	start, end, err := forecastDay(req.GetDate(), s.cfg.TimezoneOffsetHours, s.cfg.DayStartHour)
	if err != nil {
		return nil, err
	}
	rows, err := ListReminders(ctx, s.pool, req.UserId)
	if err != nil {
		return nil, status.Error(codes.Unavailable, "unable to load reminder schedules")
	}
	result := &pb.ListPlannedReminderTasksResponse{}
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return nil, status.FromContextError(err).Err()
		}
		for _, fire := range forecastReminderFires(ctx, row, start, end, s.cfg.TimezoneOffsetHours) {
			timestamp := timestamppb.New(fire)
			if timestamp.CheckValid() != nil {
				continue
			}
			operation := taskidentity.ReminderTaskOperationID(row.ID, fire)
			result.Tasks = append(result.Tasks, &pb.PlannedReminderTask{
				ReminderId: row.ID, Title: row.Title, FireAt: timestamp, TaskId: taskidentity.ReminderTaskID(operation),
			})
		}
	}
	sort.SliceStable(result.Tasks, func(i, j int) bool {
		iTask, jTask := result.Tasks[i], result.Tasks[j]
		if iTask.FireAt.AsTime().Equal(jTask.FireAt.AsTime()) {
			return iTask.ReminderId < jTask.ReminderId
		}
		return iTask.FireAt.AsTime().Before(jTask.FireAt.AsTime())
	})
	return result, nil
}
