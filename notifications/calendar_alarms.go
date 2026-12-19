package notifications

import (
	"context"
	_ "embed"
	"sort"
	"time"

	pb "notes-bot/proto/notifications"
)

//go:embed queries/calendar_alarms.sql
var calendarAlarmList string

func (s *NotificationsServer) calendarAlarms(ctx context.Context, userID int64, from, until time.Time) ([]*pb.CalendarAlarm, error) {
	rows, err := s.pool.Query(ctx, calendarAlarmList, userID, from, until)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := time.Now()
	var result []*pb.CalendarAlarm
	for rows.Next() {
		var r Reminder
		var fired bool
		var eventID string
		if err := rows.Scan(&r.ID, &r.Title, &r.ScheduleType, &r.ScheduleParams, &r.NextFireAt, &fired, &r.CreateTask, &eventID); err != nil {
			return nil, err
		}
		if fired {
			result = append(result, calendarOccurrence(&r, eventID, r.NextFireAt, true))
			continue
		}
		r.IsActive = true
		result = append(result, alarmOccurrences(ctx, &r, eventID, from, until, now, s.cfg.TimezoneOffsetHours)...)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(result, func(i, j int) bool {
		a, b := result[i], result[j]
		if a.FireUnix == b.FireUnix {
			return a.ReminderId < b.ReminderId
		}
		return a.FireUnix < b.FireUnix
	})
	return result, nil
}

func calendarOccurrence(r *Reminder, eventID string, t time.Time, fired bool) *pb.CalendarAlarm {
	return &pb.CalendarAlarm{ReminderId: r.ID, Title: r.Title, FireUnix: t.Unix(), CreateTask: r.CreateTask, Fired: fired, EventId: eventID}
}

func alarmOccurrences(ctx context.Context, r *Reminder, eventID string, from, until, now time.Time, tzOffset int) []*pb.CalendarAlarm {
	var alarms []*pb.CalendarAlarm
	if !r.IsActive {
		return alarms
	}
	if from.Before(now) {
		from = now
	}
	for start := from; start.Before(until); start = start.Add(24 * time.Hour) {
		end := start.Add(24 * time.Hour)
		if end.After(until) {
			end = until
		}
		for _, fire := range scheduleFires(ctx, r, start, end, tzOffset) {
			alarms = append(alarms, calendarOccurrence(r, eventID, fire, false))
		}
	}
	return alarms
}
