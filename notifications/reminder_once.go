package notifications

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"notes-bot/internal/taskidentity"
	pb "notes-bot/proto/notifications"
)

//go:embed queries/insert_reminder_once.sql
var insertReminderOnce string

//go:embed queries/get_reminder_by_request.sql
var getReminderByRequest string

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
		row := s.pool.QueryRow(ctx, insertReminderOnce, req.GetUserId(), requestID.String(), hash[:], req.GetTitle(), fireAt, req.GetCreateTask())
		reminder, err := scanReminder(ctx, row)
		if err == nil {
			return &pb.ReminderResponse{Success: true, Reminder: reminderToProto(reminder)}, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, status.Error(codes.Unavailable, "unable to schedule reminder")
		}
	}

	var reminderID int64
	var savedHash []byte
	err = s.pool.QueryRow(ctx, getReminderByRequest, req.GetUserId(), requestID.String()).Scan(&reminderID, &savedHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, status.Error(codes.InvalidArgument, "reminder firing time is outside the allowed window")
	}
	if err != nil {
		return nil, status.Error(codes.Unavailable, "unable to load reminder request")
	}
	if !bytes.Equal(savedHash, hash[:]) {
		return nil, status.Error(codes.AlreadyExists, "reminder request id already used with different input")
	}
	reminder, err := GetReminder(ctx, s.pool, reminderID, req.GetUserId())
	if err != nil {
		return nil, status.Error(codes.Unavailable, "unable to load scheduled reminder")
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
