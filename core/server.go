package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	"notes-bot/core/features"
	"notes-bot/internal/taskidentity"
	"notes-bot/internal/telemetry"
	pb "notes-bot/proto/notes"
)

type NotesServer struct {
	pb.UnimplementedNotesServiceServer
	calendar          CalendarStore
	notes             NoteStore
	ratings           RatingStore
	tasks             TaskStore
	voiceArchiveRelay *VoiceArchiveRelay

	rpcRequests   metric.Int64Counter
	noteFileOps   metric.Int64Counter
	ratingUpdates metric.Int64Counter
	ratingValue   metric.Int64Gauge
}

func NewNotesServer(cal CalendarStore, notes NoteStore, ratings RatingStore, tasks TaskStore) *NotesServer {
	meter := otel.GetMeterProvider().Meter("core")
	rpcRequests, _ := meter.Int64Counter("core.rpc.requests",
		metric.WithDescription("Total gRPC requests by method and status"),
	)
	noteFileOps, _ := meter.Int64Counter("core.note.file.operations",
		metric.WithDescription("Total note file operations by type"),
	)
	ratingUpdates, _ := meter.Int64Counter("core.rating.updates",
		metric.WithDescription("Total rating updates"),
	)
	ratingValue, _ := meter.Int64Gauge("core.rating.value",
		metric.WithDescription("Last recorded day rating (0-10)"),
	)
	return &NotesServer{
		calendar:      cal,
		notes:         notes,
		ratings:       ratings,
		tasks:         tasks,
		rpcRequests:   rpcRequests,
		noteFileOps:   noteFileOps,
		ratingUpdates: ratingUpdates,
		ratingValue:   ratingValue,
	}
}

func NewDefaultNotesServer() *NotesServer {
	return newDefaultNotesServer(false)
}

func NewDefaultNotesServerWithTaskEvents() *NotesServer {
	return newDefaultNotesServer(true)
}

func newDefaultNotesServer(emitTaskEvents bool) *NotesServer {
	return NewNotesServer(&realCalendarStore{}, &realNoteStore{}, &realRatingStore{}, &realTaskStore{emitEvents: emitTaskEvents})
}

func (s *NotesServer) recordRPC(ctx context.Context, method string, err *error) {
	if s.rpcRequests == nil {
		return
	}
	st := "ok"
	if *err != nil {
		st = "error"
	}
	s.rpcRequests.Add(ctx, 1,
		metric.WithAttributes(
			attribute.String("method", method),
			attribute.String("status", st),
		),
	)
}

func (s *NotesServer) GetTodayDate(ctx context.Context, req *emptypb.Empty) (resp *pb.DateResponse, err error) {
	defer s.recordRPC(ctx, "GetTodayDate", &err)
	return &pb.DateResponse{Date: s.calendar.TodayDate(ctx)}, nil
}

func (s *NotesServer) GetExistingDates(ctx context.Context, req *emptypb.Empty) (resp *pb.ExistingDatesResponse, err error) {
	defer s.recordRPC(ctx, "GetExistingDates", &err)

	ctx, span := telemetry.StartSpan(ctx)
	defer span.End()

	dates, err := s.calendar.GetExistingDates(ctx)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to get dates: %v", err)
	}
	return &pb.ExistingDatesResponse{Dates: dates}, nil
}

func (s *NotesServer) EnsureNote(ctx context.Context, req *pb.DateRequest) (resp *pb.SuccessResponse, err error) {
	defer s.recordRPC(ctx, "EnsureNote", &err)
	if err := validateDate(req.Date); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	ctx, span := telemetry.StartSpan(ctx, attribute.String("note.date", req.Date))
	defer span.End()

	if err := s.notes.EnsureNote(ctx, req.Date); err != nil {
		return nil, status.Errorf(codes.Internal, "failed to create note: %v", err)
	}
	if s.noteFileOps != nil {
		s.noteFileOps.Add(ctx, 1, metric.WithAttributes(attribute.String("operation", "ensure")))
	}
	return &pb.SuccessResponse{Success: true}, nil
}

func (s *NotesServer) GetNote(ctx context.Context, req *pb.DateRequest) (resp *pb.NoteResponse, err error) {
	defer s.recordRPC(ctx, "GetNote", &err)
	if err := validateDate(req.Date); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	ctx, span := telemetry.StartSpan(ctx, attribute.String("note.date", req.Date))
	defer span.End()

	content, err := s.notes.ReadNote(ctx, req.Date)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to read note: %v", err)
	}
	if content == "" {
		return nil, status.Errorf(codes.NotFound, "note not found for date: %s", req.Date)
	}
	if s.noteFileOps != nil {
		s.noteFileOps.Add(ctx, 1, metric.WithAttributes(attribute.String("operation", "get")))
	}
	return &pb.NoteResponse{Content: taskidentity.Visible(content)}, nil
}

func (s *NotesServer) GetRating(ctx context.Context, req *pb.DateRequest) (resp *pb.RatingResponse, err error) {
	defer s.recordRPC(ctx, "GetRating", &err)
	if err := validateDate(req.Date); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	ctx, span := telemetry.StartSpan(ctx, attribute.String("note.date", req.Date))
	defer span.End()

	content, err := s.notes.ReadNote(ctx, req.Date)
	if err != nil || content == "" {
		return &pb.RatingResponse{HasRating: false}, nil
	}
	rating := s.ratings.GetRating(ctx, content)
	if rating == nil {
		return &pb.RatingResponse{HasRating: false}, nil
	}
	return &pb.RatingResponse{HasRating: true, Rating: int32(*rating)}, nil
}

func (s *NotesServer) UpdateRating(ctx context.Context, req *pb.UpdateRatingRequest) (resp *pb.SuccessResponse, err error) {
	defer s.recordRPC(ctx, "UpdateRating", &err)
	if err := validateDate(req.Date); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	ctx, span := telemetry.StartSpan(ctx, attribute.String("note.date", req.Date))
	defer span.End()

	if err := s.ratings.UpdateRating(ctx, req.Date, int(req.Rating)); err != nil {
		return nil, status.Errorf(codes.Internal, "failed to update rating: %v", err)
	}
	if s.ratingUpdates != nil {
		s.ratingUpdates.Add(ctx, 1)
	}
	if s.ratingValue != nil {
		s.ratingValue.Record(ctx, int64(req.Rating), metric.WithAttributes(attribute.String("date", toISODate(req.Date))))
	}
	return &pb.SuccessResponse{Success: true}, nil
}

// toISODate converts "DD-Mmm-YYYY" to "YYYY-MM-DD" for correct chronological sorting in Grafana.
// Returns the original string if parsing fails.
func toISODate(date string) string {
	t, err := time.Parse("02-Jan-2006", date)
	if err != nil {
		return date
	}
	return t.Format("2006-01-02")
}

func validateDate(date string) error {
	parsed, err := time.Parse("02-Jan-2006", date)
	if err != nil || parsed.Format("02-Jan-2006") != date {
		return fmt.Errorf("date must have canonical DD-Mmm-YYYY format")
	}
	return nil
}

// LoadHistoricalRatings scans all existing notes and records their ratings as metrics.
// Should be called once after server startup.
func (s *NotesServer) LoadHistoricalRatings(ctx context.Context) {
	if s.ratingValue == nil {
		return
	}
	dates, err := s.calendar.GetExistingDates(ctx)
	if err != nil {
		return
	}

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(6)

	for _, date := range dates {
		g.Go(func() error {
			content, err := s.notes.ReadNote(gctx, date)
			if err != nil || content == "" {
				return nil
			}
			rating := s.ratings.GetRating(gctx, content)
			if rating == nil {
				return nil
			}
			s.ratingValue.Record(gctx, int64(*rating), metric.WithAttributes(attribute.String("date", toISODate(date))))
			return nil
		})
	}

	g.Wait() //nolint:errcheck
}

func (s *NotesServer) GetTasks(ctx context.Context, req *pb.DateRequest) (resp *pb.TasksResponse, err error) {
	defer s.recordRPC(ctx, "GetTasks", &err)
	if err := validateDate(req.Date); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	ctx, span := telemetry.StartSpan(ctx, attribute.String("note.date", req.Date))
	defer span.End()

	content, err := s.notes.ReadNote(ctx, req.Date)
	if err != nil && req.GetFailOnReadError() {
		return nil, status.Error(codes.Unavailable, "failed to read tasks")
	}
	if err != nil || content == "" {
		return &pb.TasksResponse{Tasks: []*pb.Task{}}, nil
	}
	rawTasks := s.tasks.ParseTasks(ctx, content)
	tasks := make([]*pb.Task, len(rawTasks))
	for i, t := range rawTasks {
		tasks[i] = taskProto(t)
	}
	return &pb.TasksResponse{Tasks: tasks, ContentHash: taskContentHash([]byte(taskidentity.Visible(content)))}, nil
}

func taskProto(task features.Task) *pb.Task {
	state := pb.TaskState_TASK_STATE_PENDING
	if task.Completed() {
		state = pb.TaskState_TASK_STATE_COMPLETED
	} else if task.Rejected() {
		state = pb.TaskState_TASK_STATE_INCOMPLETE
	}
	return &pb.Task{
		Text: task.Text, Id: task.ID, State: state,
		Index: int32(task.Index), LineNumber: int32(task.LineNumber),
		ReminderId: task.ReminderID, GeneratedTaskDate: task.GeneratedTaskDate,
	}
}

func (s *NotesServer) ToggleTask(ctx context.Context, req *pb.ToggleTaskRequest) (resp *pb.SuccessResponse, err error) {
	defer s.recordRPC(ctx, "ToggleTask", &err)
	if err := validateDate(req.Date); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	if store, ok := s.tasks.(interface {
		ToggleTaskAtomically(context.Context, string, int) error
	}); ok {
		if err := store.ToggleTaskAtomically(ctx, req.Date, int(req.TaskIndex)); err != nil {
			if errors.Is(err, errTaskIndex) {
				return nil, status.Error(codes.InvalidArgument, "invalid task index")
			}
			return nil, status.Error(codes.Internal, "task transition failed")
		}
		return &pb.SuccessResponse{Success: true}, nil
	}

	ctx, span := telemetry.StartSpan(ctx,
		attribute.String("note.date", req.Date),
		attribute.Int("task.index", int(req.TaskIndex)))
	defer span.End()

	content, readErr := s.notes.ReadNote(ctx, req.Date)
	if readErr != nil || content == "" {
		return nil, status.Errorf(codes.Internal, "failed to read note: %v", readErr)
	}
	rawTasks := s.tasks.ParseTasks(ctx, content)
	if int(req.TaskIndex) < 0 || int(req.TaskIndex) >= len(rawTasks) {
		return nil, status.Errorf(codes.InvalidArgument, "invalid task index: %d", req.TaskIndex)
	}
	currentState := rawTasks[req.TaskIndex].State
	var newState features.TaskState
	switch currentState {
	case features.TaskStatePending:
		newState = features.TaskStateCompleted
	case features.TaskStateCompleted:
		newState = features.TaskStateRejected
	case features.TaskStateRejected:
		newState = features.TaskStatePending
	}

	if err := s.tasks.SetTaskStatus(ctx, req.Date, int(req.TaskIndex), newState); err != nil {
		return nil, status.Errorf(codes.Internal, "failed to toggle task: %v", err)
	}
	return &pb.SuccessResponse{Success: true}, nil
}

func (s *NotesServer) SetTaskStatus(ctx context.Context, req *pb.SetTaskStatusRequest) (resp *pb.SuccessResponse, err error) {
	defer s.recordRPC(ctx, "SetTaskStatus", &err)
	if err := validateDate(req.Date); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	ctx, span := telemetry.StartSpan(ctx,
		attribute.String("note.date", req.Date),
		attribute.Int("task.index", int(req.TaskIndex)),
		attribute.Int("status", int(req.Status)))
	defer span.End()

	var newState features.TaskState
	switch req.Status {
	case pb.TaskStatus_TASK_STATUS_PENDING:
		newState = features.TaskStatePending
	case pb.TaskStatus_TASK_STATUS_COMPLETED:
		newState = features.TaskStateCompleted
	case pb.TaskStatus_TASK_STATUS_REJECTED:
		newState = features.TaskStateRejected
	default:
		return nil, status.Error(codes.InvalidArgument, "invalid task status")
	}

	if taskID := req.GetTaskId(); taskID != "" {
		id, parseErr := uuid.Parse(taskID)
		if parseErr != nil {
			return nil, status.Error(codes.InvalidArgument, "invalid task id")
		}
		store, ok := s.tasks.(interface {
			SetTaskStatusByID(context.Context, string, string, features.TaskState) error
		})
		if !ok {
			return nil, status.Error(codes.Unimplemented, "task identity lookup unavailable")
		}
		err = store.SetTaskStatusByID(ctx, req.Date, id.String(), newState)
		if errors.Is(err, errTaskNotFound) || errors.Is(err, fs.ErrNotExist) {
			return nil, status.Error(codes.NotFound, "task not found")
		}
		if err != nil {
			return nil, status.Error(codes.Internal, "task transition failed")
		}
		return &pb.SuccessResponse{Success: true}, nil
	}

	if err := s.tasks.SetTaskStatus(ctx, req.Date, int(req.TaskIndex), newState); err != nil {
		return nil, status.Errorf(codes.Internal, "failed to set task status: %v", err)
	}
	return &pb.SuccessResponse{Success: true}, nil
}

func (s *NotesServer) AddTask(ctx context.Context, req *pb.AddTaskRequest) (resp *pb.SuccessResponse, err error) {
	defer s.recordRPC(ctx, "AddTask", &err)
	if err := validateDate(req.Date); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	ctx, span := telemetry.StartSpan(ctx, attribute.String("note.date", req.Date))
	defer span.End()

	if err := s.tasks.AddTask(ctx, req.Date, req.TaskText); err != nil {
		return nil, status.Errorf(codes.Internal, "failed to add task: %v", err)
	}
	return &pb.SuccessResponse{Success: true}, nil
}

func (s *NotesServer) AppendToNote(ctx context.Context, req *pb.AppendRequest) (resp *pb.SuccessResponse, err error) {
	defer s.recordRPC(ctx, "AppendToNote", &err)
	if err := validateDate(req.Date); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	ctx, span := telemetry.StartSpan(ctx, attribute.String("note.date", req.Date))
	defer span.End()

	if operationID := req.GetOperationId(); operationID != "" {
		if err := validateOperationID(operationID); err != nil {
			return nil, status.Error(codes.InvalidArgument, err.Error())
		}
		store, ok := s.notes.(IdempotentNoteStore)
		if !ok {
			return nil, status.Error(codes.FailedPrecondition, "note store does not support idempotent append")
		}
		err = store.AppendToNoteOnce(ctx, req.Date, req.Text, operationID)
	} else {
		err = s.notes.AppendToNote(ctx, req.Date, req.Text)
	}
	if errors.Is(err, errInvalidAppend) {
		return nil, status.Error(codes.InvalidArgument, errInvalidAppend.Error())
	}
	if errors.Is(err, ErrOperationConflict) {
		return nil, status.Error(codes.AlreadyExists, err.Error())
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to append to note: %v", err)
	}
	if s.noteFileOps != nil {
		s.noteFileOps.Add(ctx, 1, metric.WithAttributes(attribute.String("operation", "append")))
	}
	return &pb.SuccessResponse{Success: true}, nil
}

func (s *NotesServer) AppendToNoteByPath(ctx context.Context, req *pb.AppendByPathRequest) (resp *pb.SuccessResponse, err error) {
	defer s.recordRPC(ctx, "AppendToNoteByPath", &err)

	ctx, span := telemetry.StartSpan(ctx, attribute.String("note.relpath", req.Relpath))
	defer span.End()

	if operationID := req.GetOperationId(); operationID != "" {
		if err := validateOperationID(operationID); err != nil {
			return nil, status.Error(codes.InvalidArgument, err.Error())
		}
		store, ok := s.notes.(IdempotentPathNoteStore)
		if !ok {
			return nil, status.Error(codes.FailedPrecondition, "note store does not support idempotent append by path")
		}
		err = store.AppendByPathOnce(ctx, req.Relpath, req.Text, operationID)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, status.Error(codes.NotFound, "destination note not found")
		}
	} else {
		err = s.notes.AppendByPath(ctx, req.Relpath, req.Text)
	}
	if errors.Is(err, errInvalidAppend) {
		return nil, status.Error(codes.InvalidArgument, errInvalidAppend.Error())
	}
	if errors.Is(err, ErrOperationConflict) {
		return nil, status.Error(codes.AlreadyExists, err.Error())
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to append to note: %v", err)
	}
	if s.noteFileOps != nil {
		s.noteFileOps.Add(ctx, 1, metric.WithAttributes(attribute.String("operation", "append_by_path")))
	}
	return &pb.SuccessResponse{Success: true}, nil
}

func (s *NotesServer) ListDirectory(ctx context.Context, req *pb.ListDirectoryRequest) (resp *pb.ListDirectoryResponse, err error) {
	defer s.recordRPC(ctx, "ListDirectory", &err)

	ctx, span := telemetry.StartSpan(ctx, attribute.String("browse.relpath", req.Relpath))
	defer span.End()

	entries, err := s.notes.ListDirectory(ctx, req.Relpath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, status.Error(codes.NotFound, "directory not found")
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to list directory: %v", err)
	}
	pbEntries := make([]*pb.DirEntry, len(entries))
	for i, e := range entries {
		pbEntries[i] = &pb.DirEntry{
			Name:    e.Name,
			Relpath: e.Relpath,
			IsDir:   e.IsDir,
		}
	}
	return &pb.ListDirectoryResponse{Entries: pbEntries}, nil
}

func (s *NotesServer) GetNoteByPath(ctx context.Context, req *pb.GetNoteByPathRequest) (resp *pb.NoteResponse, err error) {
	defer s.recordRPC(ctx, "GetNoteByPath", &err)

	ctx, span := telemetry.StartSpan(ctx, attribute.String("note.relpath", req.Relpath))
	defer span.End()

	content, err := s.notes.ReadNoteByPath(ctx, req.Relpath)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to read note: %v", err)
	}
	if content == "" {
		return nil, status.Errorf(codes.NotFound, "note not found: %s", req.Relpath)
	}
	return &pb.NoteResponse{Content: taskidentity.Visible(content)}, nil
}
