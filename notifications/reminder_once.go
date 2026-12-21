package notifications

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"notes-bot/internal/taskidentity"
	pb "notes-bot/proto/notifications"
)

//go:embed queries/insert_reminder_once.sql
var insertReminderOnce string

//go:embed queries/get_reminder_by_request.sql
var getReminderByRequest string

//go:embed queries/postpone_reminder_until.sql
var postponeReminderUntil string

const (
	maxReminderOverdue = 24 * time.Hour
	maxReminderAhead   = 366 * 24 * time.Hour
)

func (s *NotificationsServer) ScheduleReminderOnce(ctx context.Context, req *pb.ScheduleReminderOnceRequest) (_ *pb.ReminderResponse, err error) {
	defer s.recordRPC(ctx, "ScheduleReminderOnce", &err)
	if req.GetUserId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "reminder owner is required")
	}
	requestID, err := uuid.Parse(req.GetRequestId())
	if err != nil || requestID == uuid.Nil || requestID.String() != req.GetRequestId() {
		return nil, status.Error(codes.InvalidArgument, "request id must be a canonical UUID")
	}
	if !taskidentity.ValidTitle(req.GetTitle()) {
		return nil, status.Error(codes.InvalidArgument, "invalid reminder title")
	}
	if err := req.GetFireAt().CheckValid(); err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid reminder firing time")
	}

	fireAt := req.GetFireAt().AsTime()
	hash := reminderRequestHash(req.GetTitle(), req.GetCreateTask(), fireAt)
	now := time.Now()
	if !fireAt.Before(now.Add(-maxReminderOverdue)) && !fireAt.After(now.Add(maxReminderAhead)) {
		row := s.pool.QueryRow(ctx, insertReminderOnce, req.GetUserId(), requestID.String(), hash[:], req.GetTitle(), "once", fireAt, req.GetCreateTask(), "{}")
		reminder, err := scanReminder(ctx, row)
		if err == nil {
			return &pb.ReminderResponse{Success: true, Reminder: reminderToProto(reminder)}, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, status.Error(codes.Unavailable, "unable to schedule reminder")
		}
	}

	return s.replayReminder(ctx, req.GetUserId(), requestID.String(), hash, status.Error(codes.InvalidArgument, "reminder firing time is outside the allowed window"))
}

func (s *NotificationsServer) replayReminder(ctx context.Context, userID int64, requestID string, hash [sha256.Size]byte, missing error) (*pb.ReminderResponse, error) {
	var reminderID int64
	var savedHash []byte
	err := s.pool.QueryRow(ctx, getReminderByRequest, userID, requestID).Scan(&reminderID, &savedHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, missing
	}
	if err != nil {
		return nil, status.Error(codes.Unavailable, "unable to load reminder request")
	}
	if !bytes.Equal(savedHash, hash[:]) {
		return nil, status.Error(codes.AlreadyExists, "reminder request id already used with different input")
	}
	reminder, err := GetReminder(ctx, s.pool, reminderID, userID)
	if err != nil {
		return nil, status.Error(codes.Unavailable, "unable to load scheduled reminder")
	}
	return &pb.ReminderResponse{Success: true, Reminder: reminderToProto(reminder)}, nil
}

// CreateReminderOnce is for user-entered forms. Unlike automation jobs, late
// one-shot reminders must not fire again after being delivered on the phone.
func (s *NotificationsServer) CreateReminderOnce(ctx context.Context, req *pb.CreateReminderOnceRequest) (_ *pb.ReminderResponse, err error) {
	defer s.recordRPC(ctx, "CreateReminderOnce", &err)
	form := req.GetReminder()
	id, err := uuid.Parse(req.GetRequestId())
	if err != nil || id == uuid.Nil || id.String() != req.GetRequestId() || form.GetUserId() <= 0 || strings.TrimSpace(form.GetTitle()) == "" {
		return nil, status.Error(codes.InvalidArgument, "invalid reminder request")
	}
	if err := validateReminderRequest(form.ScheduleType, form.ScheduleParams); err != nil {
		return nil, err
	}
	params := scheduleParamsToMap(form.ScheduleParams)
	if days, ok := params["days"].([]int); ok {
		slices.Sort(days)
		params["days"] = slices.Compact(days)
	}
	paramsJSON, err := json.Marshal(params)
	if err != nil {
		return nil, status.Error(codes.Internal, "unable to encode schedule")
	}
	// Hash the original client input, never a derived date or mutable DB row.
	// A retry after midnight, a manual edit or a delivery must find its receipt.
	input, err := json.Marshal([]any{"reminder-form-v1", form.Title, form.ScheduleType, json.RawMessage(paramsJSON), form.CreateTask, req.GetFirstFireAt()})
	if err != nil {
		return nil, status.Error(codes.Internal, "unable to encode reminder")
	}
	hash := sha256.Sum256(input)
	next, err := s.nextFormFire(ctx, form.ScheduleType, params, req.GetFirstFireAt())
	if err != nil {
		return s.replayReminder(ctx, form.UserId, req.RequestId, hash, err)
	}
	row := s.pool.QueryRow(ctx, insertReminderOnce, form.UserId, req.RequestId, hash[:], form.Title, form.ScheduleType, next, form.CreateTask, paramsJSON)
	reminder, err := scanReminder(ctx, row)
	if errors.Is(err, pgx.ErrNoRows) {
		return s.replayReminder(ctx, form.UserId, req.RequestId, hash, status.Error(codes.Unavailable, "unable to load reminder request"))
	}
	if err != nil {
		return nil, status.Error(codes.Unavailable, "unable to schedule reminder")
	}
	return &pb.ReminderResponse{Success: true, Reminder: reminderToProto(reminder)}, nil
}

func (s *NotificationsServer) nextFormFire(ctx context.Context, kind string, params map[string]any, first *timestamppb.Timestamp) (time.Time, error) {
	if first == nil {
		return nextReminderFire(ctx, kind, params, s.cfg.TimezoneOffsetHours)
	}
	// Every N days is relative to the original occurrence, not the day on
	// which the device happened to reconnect. Schedules use a fixed UTC offset.
	interval := int64(paramInt(params, "interval_days", 0)) * 86400
	zone := time.FixedZone("tz", paramInt(params, "tz_offset", s.cfg.TimezoneOffsetHours)*3600)
	local := first.AsTime().In(zone)
	if kind != "custom_days" || interval <= 0 || first.CheckValid() != nil ||
		local.Hour() != paramInt(params, "hour", -1) || local.Minute() != paramInt(params, "minute", -1) ||
		local.Second() != 0 || local.Nanosecond() != 0 {
		return time.Time{}, status.Error(codes.InvalidArgument, "invalid first firing time")
	}
	next := first.Seconds
	if now := time.Now().Unix(); next <= now {
		next += ((now-next)/interval + 1) * interval
	}
	result := time.Unix(next, 0).UTC()
	if result.Year() > 9999 {
		return time.Time{}, status.Error(codes.InvalidArgument, "interval is too long")
	}
	return result, nil
}

func (s *NotificationsServer) PostponeReminderUntil(ctx context.Context, req *pb.PostponeReminderUntilRequest) (_ *pb.ReminderResponse, err error) {
	defer s.recordRPC(ctx, "PostponeReminderUntil", &err)
	if req.GetReminderId() <= 0 || req.GetUserId() <= 0 || req.GetPostponeUntil().CheckValid() != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid postponement")
	}
	until := req.PostponeUntil.AsTime().Truncate(time.Microsecond)
	now := time.Now()
	if !until.After(now) || until.After(now.Add(365*24*time.Hour)) {
		return nil, status.Error(codes.InvalidArgument, "postponement outside the allowed window")
	}
	var expected *time.Time
	if req.ExpectedFireAt != nil {
		if req.ExpectedFireAt.CheckValid() != nil {
			return nil, status.Error(codes.InvalidArgument, "invalid expected firing time")
		}
		at := req.ExpectedFireAt.AsTime()
		expected = &at
	}
	row := s.pool.QueryRow(ctx, postponeReminderUntil, req.ReminderId, req.UserId, until, expected)
	reminder, err := scanReminder(ctx, row)
	if errors.Is(err, pgx.ErrNoRows) {
		current, readErr := GetReminder(ctx, s.pool, req.ReminderId, req.UserId)
		if errors.Is(readErr, pgx.ErrNoRows) || (readErr == nil && !current.IsActive) {
			return nil, status.Error(codes.NotFound, "active reminder not found")
		}
		if readErr == nil {
			return nil, status.Error(codes.FailedPrecondition, "reminder changed")
		}
	}
	if err != nil {
		return nil, status.Error(codes.Unavailable, "unable to postpone reminder")
	}
	return &pb.ReminderResponse{Success: true, Reminder: reminderToProto(reminder)}, nil
}

func reminderRequestHash(title string, createTask bool, fireAt time.Time) [sha256.Size]byte {
	var header [13]byte
	binary.BigEndian.PutUint64(header[:8], uint64(fireAt.Unix()))
	binary.BigEndian.PutUint32(header[8:12], uint32(fireAt.Nanosecond()))
	if createTask {
		header[12] = 1
	}
	return sha256.Sum256(append(header[:], title...))
}
