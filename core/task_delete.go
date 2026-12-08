package core

import (
	"context"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"notes-bot/core/features"
	"notes-bot/internal/taskidentity"
	pb "notes-bot/proto/notes"
)

func (s *NotesServer) DeleteTask(ctx context.Context, req *pb.DeleteTaskRequest) (_ *pb.SuccessResponse, err error) {
	defer s.recordRPC(ctx, "DeleteTask", &err)
	if validateDate(req.GetDate()) != nil || req.GetTaskIndex() < 0 || strings.TrimSpace(req.GetExpectedText()) == "" {
		return nil, status.Error(codes.InvalidArgument, "invalid task selection")
	}
	store, ok := s.tasks.(interface {
		DeleteTask(context.Context, string, int, string, string, string) error
	})
	if !ok {
		return nil, status.Error(codes.FailedPrecondition, "task deletion unavailable")
	}
	if err := store.DeleteTask(ctx, req.GetDate(), int(req.GetTaskIndex()), req.GetExpectedText(), req.GetTaskId(), req.GetExpectedContentHash()); err != nil {
		return nil, err
	}
	return &pb.SuccessResponse{Success: true}, nil
}

func (r *realTaskStore) DeleteTask(ctx context.Context, date string, index int, expected, id, hash string) error {
	path, err := dailyNotePath(ctx, date)
	if err != nil {
		return status.Error(codes.InvalidArgument, "invalid date")
	}
	unlock, err := lockFile(ctx, path)
	if err != nil {
		return status.Error(codes.Internal, "unable to lock task")
	}
	defer unlock()
	if err = recoverTaskIntent(ctx, path); err != nil {
		return status.Error(codes.Internal, "unable to recover task")
	}
	content, mode, err := readMarkdown(path)
	if err != nil {
		return err
	}
	if content.Revision == missingMarkdownRevision {
		return status.Error(codes.FailedPrecondition, "task changed")
	}
	if hash == "" || hash != taskContentHash([]byte(taskidentity.Visible(content.Content))) {
		return status.Error(codes.FailedPrecondition, "note changed")
	}
	tasks := features.ParseTasks(ctx, content.Content)
	if validateTaskIDs(tasks) != nil || index < 0 || index >= len(tasks) {
		return status.Error(codes.FailedPrecondition, "task changed")
	}
	task := tasks[index]
	if task.Text != expected || task.ID != id {
		return status.Error(codes.FailedPrecondition, "task changed")
	}
	lines := strings.SplitAfter(content.Content, "\n")
	if task.LineNumber < 1 || task.LineNumber > len(lines) {
		return status.Error(codes.FailedPrecondition, "task changed")
	}
	updated := strings.Join(append(lines[:task.LineNumber-1], lines[task.LineNumber:]...), "")
	if err := writeFileAtomic(path, []byte(updated), mode.Perm()); err != nil {
		return status.Error(codes.Internal, "unable to delete task")
	}
	return nil
}
