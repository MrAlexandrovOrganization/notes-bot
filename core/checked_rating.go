package core

import (
	"context"
	"os"
	"strconv"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	pb "notes-bot/proto/notes"
)

// Compare the rating and replace only its metadata line under the diary lock.
// Empty and zero are different states.
func (s *NotesServer) SetCheckedRating(ctx context.Context, req *pb.SetCheckedRatingRequest) (resp *pb.SuccessResponse, err error) {
	defer s.recordRPC(ctx, "SetCheckedRating", &err)
	if req == nil || validateDate(req.Date) != nil || req.GetRating() < 0 || req.GetRating() > 10 || req.GetExpectedRating() < 0 || req.GetExpectedRating() > 10 || req.Rating == nil && req.ExpectedRating == nil {
		return nil, status.Error(codes.InvalidArgument, "invalid rating request")
	}
	path, err := dailyNotePath(ctx, req.Date)
	if err != nil {
		return nil, status.Error(codes.Internal, "cannot resolve day")
	}
	unlock, err := lockFile(ctx, path)
	if err != nil {
		return nil, status.Error(codes.Internal, "cannot lock day")
	}
	defer unlock()
	data, err := os.ReadFile(path)
	content := string(data)
	if os.IsNotExist(err) {
		if req.ExpectedRating != nil {
			return nil, status.Error(codes.FailedPrecondition, "day changed")
		}
		content, err = dailyTemplateContent(ctx, req.Date)
	}
	if err != nil {
		return nil, status.Error(codes.Internal, "cannot read day")
	}
	updated, ok := replaceCheckedRating(content, req)
	if !ok {
		return nil, status.Error(codes.FailedPrecondition, "rating changed or unavailable")
	}
	if err = writeFileAtomic(path, []byte(updated), 0644); err != nil {
		return nil, status.Error(codes.Internal, "cannot save day")
	}
	if s.ratingUpdates != nil {
		s.ratingUpdates.Add(ctx, 1)
	}
	return &pb.SuccessResponse{Success: true}, nil
}

func replaceCheckedRating(content string, req *pb.SetCheckedRatingRequest) (string, bool) {
	lines := strings.Split(content, "\n")
	if strings.TrimSpace(lines[0]) != "---" {
		return "", false
	}
	index, end := -1, -1
	for i := 1; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "---" || strings.HasPrefix(line, "- [") {
			end = i
			break
		}
		if strings.HasPrefix(line, "Оценка:") {
			if index >= 0 {
				return "", false
			}
			index = i
		}
	}
	if end < 0 {
		return "", false
	}
	current := ""
	if index >= 0 {
		current = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[index]), "Оценка:"))
	}
	if req.ExpectedRating == nil {
		if current != "" {
			return "", false
		}
	} else if current != strconv.Itoa(int(*req.ExpectedRating)) {
		return "", false
	}
	line := "Оценка:"
	if req.Rating != nil {
		line += " " + strconv.Itoa(int(*req.Rating))
	}
	if index < 0 {
		if strings.HasSuffix(lines[0], "\r") {
			line += "\r"
		}
		lines[end] = line + "\n" + lines[end]
	} else {
		if strings.HasSuffix(lines[index], "\r") {
			line += "\r"
		}
		lines[index] = line
	}
	return strings.Join(lines, "\n"), true
}
