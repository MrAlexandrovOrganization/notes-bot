package search

import (
	"context"
	_ "embed"
	"regexp"
	"sort"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"notes-bot/internal/taskidentity"
	pb "notes-bot/proto/search"
)

//go:embed sql/list_completed_tasks.sql
var listCompletedTasksSQL string

var checkedPrefix = regexp.MustCompile(`^\[[xX]\]\s*`)
var hiddenTaskFields = regexp.MustCompile(`<!--.*?-->|%%.*?%%`)

func taskHistory(content, from, until string) []*pb.CompletedTask {
	var tasks []*pb.CompletedTask
	visitCompletedTasks(content, func(date string, raw []byte) {
		if date < from || date >= until {
			return
		}
		line := strings.TrimSpace(string(raw))
		id := taskidentity.TaskIdentity(line).ID
		title := checkedPrefix.ReplaceAllString(line, "")
		title = hiddenTaskFields.ReplaceAllString(title, "")
		title = strings.Join(strings.Fields(completionField.ReplaceAllString(title, "")), " ")
		if title != "" {
			tasks = append(tasks, &pb.CompletedTask{Id: id, Title: title, Date: date})
		}
	})
	return tasks
}

// CompletedTasks only reads indexed revisions containing the requested dates.
// Historical search snapshots normally omit internal task identity markers.
func (s *SearchServer) CompletedTasks(ctx context.Context, req *pb.CompletedTasksRequest) (*pb.CompletedTasksResponse, error) {
	from, errFrom := time.Parse(time.DateOnly, req.GetDateFrom())
	until, errUntil := time.Parse(time.DateOnly, req.GetDateUntil())
	if errFrom != nil || errUntil != nil || from.Year() <= 0 || !until.After(from) || until.Sub(from) > 42*24*time.Hour {
		return nil, status.Error(codes.InvalidArgument, "invalid completion interval")
	}
	var dates []string
	for day := from; day.Before(until); day = day.AddDate(0, 0, 1) {
		dates = append(dates, day.Format(time.DateOnly))
	}
	rows, err := s.pool.Query(ctx, listCompletedTasksSQL, dates)
	if err != nil {
		return nil, status.Error(codes.Unavailable, "completion index unavailable")
	}
	defer rows.Close()
	res := new(pb.CompletedTasksResponse)
	for rows.Next() {
		var content string
		if err := rows.Scan(&content); err != nil {
			return nil, status.Error(codes.Unavailable, "cannot read completion index")
		}
		res.Tasks = append(res.Tasks, taskHistory(content, req.DateFrom, req.DateUntil)...)
		if len(res.Tasks) > 5000 {
			return nil, status.Error(codes.ResourceExhausted, "completion interval too large")
		}
	}
	if rows.Err() != nil {
		return nil, status.Error(codes.Unavailable, "completion index interrupted")
	}
	sort.SliceStable(res.Tasks, func(i, j int) bool { return res.Tasks[i].Date < res.Tasks[j].Date })
	return res, nil
}
