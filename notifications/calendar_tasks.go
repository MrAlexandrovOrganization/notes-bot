package notifications

import (
	"context"
	_ "embed"

	"notes-bot/internal/taskactions"
)

//go:embed queries/calendar_enqueue.sql
var calendarEnqueue string

//go:embed queries/calendar_claim.sql
var calendarClaim string

//go:embed queries/calendar_ack.sql
var calendarAck string

//go:embed queries/calendar_expire.sql
var calendarExpire string

// The UUID stored in the event is also the immutable Core operation key.
type calendarQueue struct{ taskactions.PostgresQueue }

func (q calendarQueue) ClaimTask(ctx context.Context, user int64) (*taskactions.Job, error) {
	job, err := q.PostgresQueue.ClaimTask(ctx, user)
	if job != nil {
		job.TaskID = job.OperationKey
	}
	return job, err
}

func (s *NotificationsServer) CalendarTaskQueue() taskactions.Queue {
	return calendarQueue{taskactions.PostgresQueue{Pool: s.pool, ClaimSQL: calendarClaim, CompleteSQL: calendarAck, ExpireSQL: calendarExpire}}
}
