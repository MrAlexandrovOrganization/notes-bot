package clients

import (
	"context"
	"errors"
	pb "notes-bot/proto/notes"
)

type CheckedTaskService interface {
	SetCheckedTask(context.Context, string, int, string, string, string, pb.TaskState) (bool, error)
}

func (c *CoreClient) SetCheckedTask(ctx context.Context, date string, index int, text, id, revision string, state pb.TaskState) (bool, error) {
	req := &pb.SetTaskStatusRequest{Date: date, TaskIndex: int32(index), ExpectedText: text, TaskId: id, ExpectedContentHash: revision}
	switch state {
	case pb.TaskState_TASK_STATE_PENDING:
		req.Status = pb.TaskStatus_TASK_STATUS_PENDING
	case pb.TaskState_TASK_STATE_COMPLETED:
		req.Status = pb.TaskStatus_TASK_STATUS_COMPLETED
	case pb.TaskState_TASK_STATE_INCOMPLETE:
		req.Status = pb.TaskStatus_TASK_STATUS_REJECTED
	default:
		return false, errors.New("invalid task state")
	}
	resp, err := c.stub.SetCheckedTask(ctx, req)
	return resp.GetSuccess(), err
}
