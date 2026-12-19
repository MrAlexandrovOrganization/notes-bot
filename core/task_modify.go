package core

import (
	"context"
	"slices"
	"strings"
	"unicode"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"notes-bot/core/features"
	"notes-bot/internal/taskidentity"
	pb "notes-bot/proto/notes"
)

func (s *NotesServer) ModifyTask(ctx context.Context, req *pb.ModifyTaskRequest) (_ *pb.SuccessResponse, err error) {
	defer s.recordRPC(ctx, "ModifyTask", &err)
	selected := req.GetSelection()
	if validateDate(selected.GetDate()) != nil || selected.GetTaskIndex() < 0 || strings.TrimSpace(selected.GetExpectedText()) == "" || selected.GetExpectedContentHash() == "" {
		return nil, status.Error(codes.InvalidArgument, "invalid task selection")
	}
	store, ok := s.tasks.(interface {
		rewriteTask(context.Context, *pb.DeleteTaskRequest, taskRewrite) error
	})
	if !ok {
		return nil, status.Error(codes.Unimplemented, "task changes unavailable")
	}
	var rewrite taskRewrite
	switch change := req.GetChange().(type) {
	case *pb.ModifyTaskRequest_NewText:
		if !taskidentity.ValidTitle(change.NewText) {
			return nil, status.Error(codes.InvalidArgument, "invalid task title")
		}
		rewrite = editTaskText(strings.TrimSpace(change.NewText))
	case *pb.ModifyTaskRequest_Destination:
		if change.Destination < 0 {
			return nil, status.Error(codes.InvalidArgument, "invalid task destination")
		}
		rewrite = moveTaskBlock(int(change.Destination))
	default:
		return nil, status.Error(codes.InvalidArgument, "missing task change")
	}
	if err := store.rewriteTask(ctx, selected, rewrite); err != nil {
		return nil, err
	}
	return &pb.SuccessResponse{Success: true}, nil
}

func editTaskText(title string) taskRewrite {
	return func(lines []string, tasks []features.Task, index int) error {
		task := tasks[index]
		pos := task.LineNumber - 1
		line := lines[pos]
		// All supported checkboxes are five bytes. Only replace the visible title,
		// retaining the original checkbox, whitespace, completion date and identity.
		trimmed := strings.TrimLeftFunc(line, unicode.IsSpace)
		if len(trimmed) < 5 || !strings.HasPrefix(trimmed, "- [") {
			return status.Error(codes.FailedPrecondition, "unsupported task line")
		}
		rest := strings.TrimLeftFunc(trimmed[5:], unicode.IsSpace)
		if !strings.HasPrefix(rest, task.Text) {
			return status.Error(codes.FailedPrecondition, "task changed")
		}
		lines[pos] = line[:len(line)-len(rest)] + title + rest[len(task.Text):]
		return nil
	}
}

// Only rotate contiguous sibling subtrees. A heading, a continuation line,
// ambiguous indentation or a boundary inside a subtree makes the move unsafe.
func moveTaskBlock(destination int) taskRewrite {
	return func(lines []string, tasks []features.Task, index int) error {
		unsafeMove := status.Error(codes.FailedPrecondition, "unsafe task move")
		if destination >= len(tasks) {
			return unsafeMove
		}
		if index == destination {
			return nil
		}
		indent := func(i int) string {
			line := lines[tasks[i].LineNumber-1]
			return line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		}
		base := indent(index)
		end := index + 1
		for end < len(tasks) && indent(end) != base && strings.HasPrefix(indent(end), base) {
			end++
		}
		// Moving down shifts the insertion boundary by the size of the removed block.
		first, last := min(index, destination), max(index, destination)+(end-index)
		if last > len(tasks) || indent(first) != base {
			return unsafeMove
		}
		for i := first; i < last; i++ {
			if !strings.HasPrefix(indent(i), base) || tasks[i].LineNumber != tasks[first].LineNumber+i-first {
				return unsafeMove
			}
		}
		if last < len(tasks) && indent(last) != base && !strings.HasPrefix(base, indent(last)) {
			return unsafeMove
		}
		startLine := tasks[first].LineNumber - 1
		after := tasks[last-1].LineNumber
		if after >= len(lines) {
			return unsafeMove
		}
		// A non-task directly below the last sibling may belong to that task.
		if last == len(tasks) || tasks[last].LineNumber != after+1 {
			for _, line := range lines[after:] {
				if strings.TrimSpace(line) == "" {
					continue
				}
				if strings.TrimSpace(line) != "---" {
					return unsafeMove
				}
				break
			}
		}
		block := lines[startLine:after]
		pivot := index - first
		if index < destination {
			pivot = end - index
		}
		slices.Reverse(block[:pivot])
		slices.Reverse(block[pivot:])
		slices.Reverse(block)
		return nil
	}
}
