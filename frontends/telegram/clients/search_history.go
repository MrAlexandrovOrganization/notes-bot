package clients

import (
	"context"

	pb "notes-bot/proto/search"
)

type CompletedTask struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Date  string `json:"date"`
}

func (c *SearchClient) CompletedTasks(ctx context.Context, from, until string) ([]CompletedTask, error) {
	result, err := c.stub.CompletedTasks(ctx, &pb.CompletedTasksRequest{DateFrom: from, DateUntil: until})
	if err != nil {
		return nil, err
	}
	items := make([]CompletedTask, 0, len(result.Tasks))
	for _, task := range result.Tasks {
		items = append(items, CompletedTask{ID: task.Id, Title: task.Title, Date: task.Date})
	}
	return items, nil
}
