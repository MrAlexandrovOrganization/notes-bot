package webapp

import (
	"context"
	"time"

	"github.com/google/uuid"

	"notes-bot/internal/commanddraft"
	pb "notes-bot/proto/notes"
)

func (a *App) findCommandTasks(ctx context.Context, d *commanddraft.Draft, now time.Time) error {
	date, err := time.Parse(time.DateOnly, d.Date)
	if err != nil {
		return err
	}
	if now.Hour() < a.Cfg.DayStartHour {
		date = date.AddDate(0, 0, -1)
		d.Date = date.Format(time.DateOnly)
	}
	tasks, err := a.Core.GetTasks(ctx, date.Format("02-Jan-2006"))
	if err != nil {
		return err
	}
	for _, task := range tasks {
		if task.State != pb.TaskState_TASK_STATE_PENDING || task.Completed || task.Revision == "" || !commanddraft.Match(d.Title, task.Text) {
			continue
		}
		d.Candidates = append(d.Candidates, commanddraft.Candidate{Key: uuid.NewString(), Index: task.Index, Title: task.Text, ID: task.ID, Revision: task.Revision})
	}
	if len(d.Candidates) == 1 && d.Title != "" {
		d.Selection = d.Candidates[0].Key
	}
	return nil
}

func (a *App) prepareCompletion(ctx context.Context, id string, d commanddraft.Draft) (func(context.Context) (bool, error), error) {
	if d.Time != "" || d.Selection == "" || d.Title == "" {
		return nil, nil
	}
	saved, err := a.Commands.Proposal(ctx, id)
	if err != nil {
		return nil, err
	}
	if saved.Kind != "complete_task" || saved.Date != d.Date {
		return nil, nil
	}
	date, err := time.Parse(time.DateOnly, saved.Date)
	if err != nil {
		return nil, err
	}
	for _, task := range saved.Candidates {
		if task.Key != d.Selection || task.Title != d.Title || task.Revision == "" {
			continue
		}
		return func(ctx context.Context) (bool, error) {
			return a.setSelectedTask(ctx, date.Format("02-Jan-2006"), task.Index, task.Title, task.ID, task.Revision, pb.TaskState_TASK_STATE_COMPLETED)
		}, nil
	}
	return nil, nil
}
