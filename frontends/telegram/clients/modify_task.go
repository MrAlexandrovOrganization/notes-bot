package clients

import (
	"context"

	pb "notes-bot/proto/notes"
)

type ModifyTaskService interface {
	ModifyTask(context.Context, *pb.ModifyTaskRequest) (bool, error)
}

func (c *CoreClient) ModifyTask(ctx context.Context, req *pb.ModifyTaskRequest) (bool, error) {
	resp, err := c.stub.ModifyTask(ctx, req)
	return resp.GetSuccess(), err
}
