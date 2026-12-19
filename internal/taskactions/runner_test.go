package taskactions

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	pb "notes-bot/proto/notes"
)

type taskActionQueue struct {
	job     Job
	success bool
}

func (q *taskActionQueue) ClaimTask(context.Context, int64) (*Job, error) {
	return &q.job, nil
}

func (q *taskActionQueue) CompleteTask(_ context.Context, _, _ int64, _ string, success bool) error {
	q.success = success
	return nil
}

type taskActionCore struct {
	pb.NotesServiceClient
	request    *pb.AddTaskOnceRequest
	withOrigin bool
	err        error
}

func (c *taskActionCore) AddTaskOnce(_ context.Context, req *pb.AddTaskOnceRequest, _ ...grpc.CallOption) (*pb.SuccessResponse, error) {
	c.request = req
	return &pb.SuccessResponse{Success: c.err == nil}, c.err
}

func (c *taskActionCore) AddAutomationTaskOnce(ctx context.Context, req *pb.AddTaskOnceRequest, opts ...grpc.CallOption) (*pb.SuccessResponse, error) {
	c.withOrigin = true
	return c.AddTaskOnce(ctx, req, opts...)
}

func TestRunOnePreservesOperationKeyAndUsesTheQueuedOrigin(t *testing.T) {
	for _, scenario := range []struct {
		name string
		rule int64
		err  error
	}{
		{name: "legacy automation job"},
		{name: "sourced job", rule: 42},
		{name: "sourced job with lost response", rule: 42, err: errors.New("synthetic core error")},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			q := &taskActionQueue{job: Job{
				ID: 1, AutomationRuleID: scenario.rule, ExpiresAt: time.Now().Add(time.Hour),
				Date: "02-Dec-2026", Text: "Synthetic task", OperationKey: "producer:event",
			}}
			client := &taskActionCore{err: scenario.err}
			found, err := runOne(t.Context(), client, q, "automation", 101)
			require.True(t, found)
			require.ErrorIs(t, err, scenario.err)
			require.Equal(t, scenario.err == nil, q.success)
			require.NotNil(t, client.request)
			require.Equal(t, "task-action:automation:producer:event", client.request.OperationId)
			require.Equal(t, scenario.rule, client.request.AutomationRuleId)
			require.Equal(t, scenario.rule != 0, client.withOrigin)
		})
	}
}

func TestCalendarJobBindsPermanentID(t *testing.T) {
	const id = "5e274fb7-7fed-4510-abad-db21a47386fb"
	q := &taskActionQueue{job: Job{TaskID: id, OperationKey: id, Date: "21-Dec-2026", Text: "Встреча", ExpiresAt: time.Now().Add(time.Hour)}}
	core := new(taskActionCore)
	found, err := runOne(t.Context(), core, q, "calendar", 42)
	require.True(t, found)
	require.NoError(t, err)
	require.Equal(t, id, core.request.TaskId)
	require.Equal(t, "task-action:calendar:"+id, core.request.OperationId)
	require.False(t, core.withOrigin)
}
