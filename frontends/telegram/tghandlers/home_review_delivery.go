package tghandlers

import (
	"context"
	"errors"
	"time"

	"github.com/mymmrac/telego"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "notes-bot/proto/georeminders/v1"
	loc "notes-bot/proto/location/v1"
)

func (a *App) deliverHomeReview(ctx context.Context, bot *telego.Bot) (bool, error) {
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	out, err := a.Geo.ClaimHomeReviewNotification(callCtx, &pb.ClaimHomeReviewNotificationRequest{
		UserId: a.Cfg.RootID, Request: &loc.ClaimHomeReviewNotificationRequest{},
	})
	cancel()
	if err != nil {
		return false, err
	}
	episode := out.GetEpisode()
	if episode == nil {
		return false, nil
	}
	if out.GetLeaseToken() == "" {
		return true, errors.New("GPS review delivery lease missing")
	}
	// A manual reply may have reached Location before the notification was claimed.
	var sendErr error
	if episode.GetDecision() == "pending" {
		sendCtx, sendCancel := context.WithTimeout(ctx, 15*time.Second)
		sendErr = a.sendHomeReviewCard(sendCtx, bot, a.Cfg.RootID, episode, false)
		sendCancel()
	}
	// Finish the lease even if shutdown was requested during the Telegram call.
	ackCtx, ackCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer ackCancel()
	_, ackErr := a.Geo.CompleteHomeReviewNotification(ackCtx, &pb.CompleteHomeReviewNotificationRequest{
		UserId: a.Cfg.RootID,
		Request: &loc.CompleteHomeReviewNotificationRequest{
			EpisodeId: episode.GetId(), LeaseToken: out.GetLeaseToken(), Success: sendErr == nil,
		},
	})
	if ackErr != nil {
		return true, ackErr
	}
	return true, sendErr
}

func (a *App) RunHomeReviewDeliveries(ctx context.Context, bot *telego.Bot) {
	if a.Geo == nil || a.Cfg.RootID <= 0 {
		return
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		for i := 0; i < homeReviewPageSize && ctx.Err() == nil; i++ {
			claimed, err := a.deliverHomeReview(ctx, bot)
			if err != nil {
				if status.Code(err) != codes.Unimplemented && ctx.Err() == nil {
					a.Logger.Warn("GPS review delivery failed; retry retained")
				}
				break
			}
			if !claimed {
				break
			}
		}
	}
}
