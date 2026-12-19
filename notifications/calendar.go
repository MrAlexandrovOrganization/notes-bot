package notifications

import (
	"context"
	_ "embed"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"notes-bot/internal/taskidentity"
	"notes-bot/internal/timeutil"
	pb "notes-bot/proto/notifications"
)

//go:embed queries/calendar_list.sql
var calendarList string

//go:embed queries/calendar_create.sql
var calendarCreate string

//go:embed queries/calendar_update.sql
var calendarUpdate string

//go:embed queries/calendar_lock.sql
var calendarLock string

//go:embed queries/calendar_delete.sql
var calendarDelete string

//go:embed queries/calendar_cancel.sql
var calendarCancel string

//go:embed queries/calendar_alarm.sql
var calendarAlarm string

func validCalendarID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id != uuid.Nil && id.String() == value
}

func validCalendarEvent(e *pb.CalendarEvent) bool {
	if e == nil || !validCalendarID(e.Id) || e.Version < 0 || e.EndUnix <= e.StartUnix ||
		e.StartUnix < 0 || e.EndUnix > 253402300799 || e.TzOffset < -12 || e.TzOffset > 14 ||
		e.ReminderMinutes < -1 || e.ReminderMinutes > 10080 ||
		strings.TrimSpace(e.Title) == "" || utf8.RuneCountInString(e.Title) > 200 ||
		utf8.RuneCountInString(e.Category) > 40 || strings.ContainsAny(e.Title+e.Category, "\x00\r\n") {
		return false
	}
	if e.TaskId == "" {
		return e.TaskDate == ""
	}
	day, err := time.Parse("02-Jan-2006", e.TaskDate)
	return validCalendarID(e.TaskId) && err == nil && day.Format("02-Jan-2006") == e.TaskDate
}

func calendarError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return status.Error(codes.Aborted, "calendar event changed")
	}
	return status.Error(codes.Unavailable, "calendar unavailable")
}

func (s *NotificationsServer) ListCalendarEvents(ctx context.Context, r *pb.ListCalendarEventsRequest) (*pb.ListCalendarEventsResponse, error) {
	if r.GetUserId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "invalid owner")
	}
	includeAlarms := r.FromUnix != 0 || r.UntilUnix != 0
	if includeAlarms && (r.FromUnix < 0 || r.UntilUnix <= r.FromUnix || r.UntilUnix > 253402300800 || r.UntilUnix-r.FromUnix > 42*86400) {
		return nil, status.Error(codes.InvalidArgument, "invalid calendar window")
	}
	rows, err := s.pool.Query(ctx, calendarList, r.UserId)
	if err != nil {
		return nil, calendarError(err)
	}
	defer rows.Close()
	out := new(pb.ListCalendarEventsResponse)
	for rows.Next() {
		e := new(pb.CalendarEvent)
		var start, end time.Time
		if err := rows.Scan(&e.Id, &e.Version, &e.Title, &start, &end, &e.Category, &e.TaskId, &e.TaskDate, &e.ReminderMinutes, &e.TzOffset); err != nil {
			return nil, calendarError(err)
		}
		e.StartUnix, e.EndUnix = start.Unix(), end.Unix()
		out.Events = append(out.Events, e)
	}
	if err := rows.Err(); err != nil {
		return nil, calendarError(err)
	}
	if includeAlarms {
		out.Alarms, err = s.calendarAlarms(ctx, r.UserId, time.Unix(r.FromUnix, 0), time.Unix(r.UntilUnix, 0))
		if err != nil {
			return nil, calendarError(err)
		}
	}
	return out, nil
}

// Lock the exact version before touching its alarm. A stale write rolls back both operations.
func cancelCalendarAlarm(ctx context.Context, tx pgx.Tx, query string, user int64, id string, version int64) error {
	var old *int32
	if err := tx.QueryRow(ctx, query, user, id, version).Scan(&old); err != nil {
		return err
	}
	if old == nil {
		return nil
	}
	_, err := tx.Exec(ctx, calendarCancel, user, *old)
	return err
}

func (s *NotificationsServer) SaveCalendarEvent(ctx context.Context, r *pb.SaveCalendarEventRequest) (*pb.CalendarEvent, error) {
	if r.GetUserId() <= 0 || !validCalendarEvent(r.GetEvent()) {
		return nil, status.Error(codes.InvalidArgument, "invalid event")
	}
	e := proto.Clone(r.Event).(*pb.CalendarEvent)
	start, end := time.Unix(e.StartUnix, 0), time.Unix(e.EndUnix, 0)
	if r.CreateTask {
		if s.cfg.CalendarOwner != r.UserId {
			return nil, status.Error(codes.FailedPrecondition, "calendar task queue unavailable")
		}
		if e.TaskId != "" || !taskidentity.ValidTitle(e.Title) {
			return nil, status.Error(codes.InvalidArgument, "invalid calendar task")
		}
		e.TaskId = uuid.NewString()
		e.TaskDate = start.In(timeutil.FixedZone(int(e.TzOffset))).Format("02-Jan-2006")
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if e.Version > 0 {
			if err := cancelCalendarAlarm(ctx, tx, calendarLock, r.UserId, e.Id, e.Version); err != nil {
				return err
			}
		}
		var alarm *int32
		fire := start.Add(-time.Duration(e.ReminderMinutes) * time.Minute)
		if e.ReminderMinutes >= 0 && fire.After(time.Now()) {
			local := fire.In(timeutil.FixedZone(int(e.TzOffset)))
			params := map[string]any{"hour": local.Hour(), "minute": local.Minute(), "date": local.Format(time.DateOnly), "tz_offset": e.TzOffset}
			if err := tx.QueryRow(ctx, calendarAlarm, r.UserId, e.Title, params, fire).Scan(&alarm); err != nil {
				return err
			}
		}
		query := calendarCreate
		args := []any{r.UserId, e.Id, e.Title, start, end, e.Category, e.TaskId, e.TaskDate, e.ReminderMinutes, e.TzOffset, alarm}
		if e.Version > 0 {
			query = calendarUpdate
			args = append(args, e.Version)
		}
		if err := tx.QueryRow(ctx, query, args...).Scan(&e.Version); err != nil {
			return err
		}
		if r.CreateTask {
			_, err := tx.Exec(ctx, calendarEnqueue, e.TaskId, r.UserId, e.TaskDate, e.Title)
			return err
		}
		return nil
	})
	if err != nil {
		return nil, calendarError(err)
	}
	return e, nil
}

func (s *NotificationsServer) DeleteCalendarEvent(ctx context.Context, r *pb.DeleteCalendarEventRequest) (*pb.SuccessResponse, error) {
	if r.GetUserId() <= 0 || !validCalendarID(r.Id) || r.Version < 1 {
		return nil, status.Error(codes.InvalidArgument, "invalid event")
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return cancelCalendarAlarm(ctx, tx, calendarDelete, r.UserId, r.Id, r.Version)
	})
	if err != nil {
		return nil, calendarError(err)
	}
	return &pb.SuccessResponse{Success: true}, nil
}
