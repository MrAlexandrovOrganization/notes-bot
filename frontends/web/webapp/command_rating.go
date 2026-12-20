package webapp

import (
	"context"
	"time"

	"notes-bot/frontends/telegram/clients"
	"notes-bot/internal/commanddraft"
	pb "notes-bot/proto/notes"
)

func ratingKind(kind string) bool { return kind == "set_rating" || kind == "clear_rating" }

func (a *App) previewRating(ctx context.Context, d *commanddraft.Draft, now time.Time) error {
	day, err := time.Parse(time.DateOnly, d.Date)
	if err != nil {
		return err
	}
	if now.Hour() < a.Cfg.DayStartHour {
		day = day.AddDate(0, 0, -1)
	}
	d.Date = day.Format(time.DateOnly)
	score, present, err := a.Core.GetRating(ctx, day.Format("02-Jan-2006"))
	if err != nil {
		return err
	}
	if present {
		d.PreviousRating = &score
	}
	return nil
}

func (a *App) prepareRating(ctx context.Context, id string, d commanddraft.Draft) (func(context.Context) (bool, error), error) {
	core, ok := a.Core.(clients.CheckedRatingService)
	if !ok || d.Title != "" || d.Time != "" || d.Selection != "" || d.PreviousRating != nil {
		return nil, nil
	}
	if (d.Kind == "set_rating") != (d.Rating != nil) || d.Rating != nil && (*d.Rating < 0 || *d.Rating > 10) {
		return nil, nil
	}
	saved, err := a.Commands.Proposal(ctx, id)
	if err != nil {
		return nil, err
	}
	if saved.Kind != d.Kind || saved.Date != d.Date || d.Kind == "clear_rating" && saved.PreviousRating == nil {
		return nil, nil
	}
	day, err := time.Parse(time.DateOnly, saved.Date)
	if err != nil {
		return nil, nil
	}
	req := &pb.SetCheckedRatingRequest{Date: day.Format("02-Jan-2006")}
	if d.Rating != nil {
		v := int32(*d.Rating)
		req.Rating = &v
	}
	if saved.PreviousRating != nil {
		if *saved.PreviousRating < 0 || *saved.PreviousRating > 10 {
			return nil, nil
		}
		v := int32(*saved.PreviousRating)
		req.ExpectedRating = &v
	}
	return func(ctx context.Context) (bool, error) { return core.SetCheckedRating(ctx, req) }, nil
}
