package clients

import (
	"context"
	pb "notes-bot/proto/notes"
)

type CheckedRatingService interface {
	SetCheckedRating(context.Context, *pb.SetCheckedRatingRequest) (bool, error)
}

func (c *CoreClient) SetCheckedRating(ctx context.Context, req *pb.SetCheckedRatingRequest) (bool, error) {
	resp, err := c.stub.SetCheckedRating(ctx, req)
	return resp.GetSuccess(), err
}
