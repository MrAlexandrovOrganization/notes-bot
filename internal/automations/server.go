package automations

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"notes-bot/internal/automationevents"
	"notes-bot/internal/taskactions"
	pb "notes-bot/proto/automation/v1"
	notes "notes-bot/proto/notes"
	notifications "notes-bot/proto/notifications"
)

type ReminderReader interface {
	GetReminder(context.Context, *notifications.GetReminderRequest) (*notifications.ReminderResponse, error)
}

type Server struct {
	pb.UnimplementedAutomationsServiceServer
	Store     *Store
	Owner     int64
	Core      notes.NotesServiceClient
	Events    pb.CoreEventsServiceClient
	Reminders ReminderReader
}

func (s *Server) authorize(user int64) error {
	if s.Owner <= 0 || s.Owner != user {
		return status.Error(codes.PermissionDenied, "owner required")
	}
	return nil
}
func safeError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return status.Error(codes.NotFound, "not found")
	}
	return status.Error(codes.Unavailable, "automations temporarily unavailable")
}
func validateRule(r *pb.Rule) error {
	if r == nil || (r.GetNotify() == nil && r.GetCreateTask() == nil) {
		return status.Error(codes.InvalidArgument, "task trigger and at least one action required")
	}
	if t := r.GetTaskStatus(); t != nil {
		if _, err := time.Parse("02-Jan-2006", t.Date); err != nil {
			return status.Error(codes.InvalidArgument, "invalid task date")
		}
		if _, err := uuid.Parse(t.TaskId); err != nil {
			return status.Error(codes.InvalidArgument, "invalid task id")
		}
		if !automationevents.ValidStatus(t.TargetStatus) {
			return status.Error(codes.InvalidArgument, "invalid target status")
		}
	} else {
		var id int64
		var target pb.TaskStatus
		occurrence, generated := generatedOccurrence(r)
		if t := r.GetReminderTaskStatus(); t != nil {
			id, target = t.ReminderId, t.TargetStatus
		} else if t := r.GetAutomationTaskStatus(); t != nil {
			id, target = t.RuleId, t.TargetStatus
		}
		if !generated || id <= 0 || !automationevents.ValidStatus(target) || r.Repeat || !validOccurrence(occurrence) {
			return status.Error(codes.InvalidArgument, "invalid generated task trigger")
		}
	}
	if notify := r.GetNotify(); notify != nil {
		notify.Text = strings.TrimSpace(notify.Text)
		if !utf8.ValidString(notify.Text) || notify.Text == "" || utf8.RuneCountInString(notify.Text) > 500 {
			return status.Error(codes.InvalidArgument, "invalid notification text")
		}
	}
	if task := r.GetCreateTask(); task != nil {
		task.Text = strings.TrimSpace(task.Text)
		if !taskactions.ValidTitle(task.Text) {
			return status.Error(codes.InvalidArgument, "invalid task text")
		}
	}
	if r.DelaySeconds < 0 || r.DelaySeconds > 2592000 {
		return status.Error(codes.InvalidArgument, "delay must be between zero and thirty days")
	}
	return nil
}
func (s *Server) CreateRule(ctx context.Context, r *pb.CreateRuleRequest) (*pb.CreateRuleResponse, error) {
	if err := s.authorize(r.GetUserId()); err != nil {
		return nil, err
	}
	if _, err := uuid.Parse(r.GetRequestId()); err != nil {
		return nil, status.Error(codes.InvalidArgument, "request id required")
	}
	if err := validateRule(r.Rule); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := s.resolveRuleSource(ctx, r.UserId, r.Rule); err != nil {
		return nil, err
	}
	err := s.Store.Create(ctx, r.UserId, r.RequestId, r.Rule)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, status.Error(codes.FailedPrecondition, "request conflict or rule limit reached")
	case errors.Is(err, errTaskProducerNotFound):
		return nil, status.Error(codes.NotFound, errTaskProducerNotFound.Error())
	case errors.Is(err, errTaskProducerNoAction):
		return nil, status.Error(codes.FailedPrecondition, errTaskProducerNoAction.Error())
	}
	return &pb.CreateRuleResponse{Rule: r.Rule}, safeError(err)
}

func (s *Server) resolveRuleSource(ctx context.Context, user int64, r *pb.Rule) error {
	if r.GetAutomationTaskStatus() != nil {
		// Store resolves the immutable parent within the rule creation transaction.
		return nil
	}
	if trigger := r.GetReminderTaskStatus(); trigger != nil {
		if s.Reminders == nil {
			return status.Error(codes.Unavailable, "reminders temporarily unavailable")
		}
		resp, err := s.Reminders.GetReminder(ctx, &notifications.GetReminderRequest{UserId: user, ReminderId: trigger.ReminderId})
		if status.Code(err) == codes.NotFound {
			return status.Error(codes.NotFound, "reminder not found")
		}
		if err != nil {
			return safeError(err)
		}
		reminder := resp.GetReminder()
		if reminder.GetId() != trigger.ReminderId || reminder.GetUserId() != user {
			return status.Error(codes.NotFound, "reminder not found")
		}
		if !reminder.GetCreateTask() || !taskactions.ValidTitle(reminder.GetTitle()) {
			return status.Error(codes.FailedPrecondition, "reminder does not create a trackable task")
		}
		r.TaskTitle = automationevents.TaskLabel(reminder.Title)
		return nil
	}
	trigger := r.GetTaskStatus()
	tasks, err := s.Core.GetTasks(ctx, &notes.DateRequest{Date: trigger.Date})
	if err != nil {
		return safeError(err)
	}
	found := false
	for _, t := range tasks.Tasks {
		if t.Id == trigger.TaskId {
			if found {
				return status.Error(codes.FailedPrecondition, "duplicate task identity")
			}
			found = true
			r.TaskTitle = automationevents.TaskLabel(t.Text)
		}
	}
	if !found {
		return status.Error(codes.NotFound, "tracked task not found")
	}
	return nil
}
func (s *Server) ListRules(ctx context.Context, r *pb.ListRulesRequest) (*pb.ListRulesResponse, error) {
	if err := s.authorize(r.GetUserId()); err != nil {
		return nil, err
	}
	out, err := s.Store.Rules(ctx, r.UserId)
	return &pb.ListRulesResponse{Rules: out}, safeError(err)
}
func (s *Server) DeleteRule(ctx context.Context, r *pb.DeleteRuleRequest) (*pb.DeleteRuleResponse, error) {
	if err := s.authorize(r.GetUserId()); err != nil {
		return nil, err
	}
	if r.GetRuleId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "invalid rule id")
	}
	_, err := s.Store.Pool.Exec(ctx, query("delete"), r.UserId, r.RuleId)
	return &pb.DeleteRuleResponse{}, safeError(err)
}
func (s *Server) ListExecutions(ctx context.Context, r *pb.ListExecutionsRequest) (*pb.ListExecutionsResponse, error) {
	if err := s.authorize(r.GetUserId()); err != nil {
		return nil, err
	}
	if _, err := s.Store.Pool.Exec(ctx, query("expire")); err != nil {
		return nil, safeError(err)
	}
	if _, err := s.Store.Pool.Exec(ctx, query("expire_task")); err != nil {
		return nil, safeError(err)
	}
	out, err := s.Store.Executions(ctx, r.UserId)
	return &pb.ListExecutionsResponse{Executions: out}, safeError(err)
}
func (s *Server) CancelExecution(ctx context.Context, r *pb.CancelExecutionRequest) (*pb.CancelExecutionResponse, error) {
	if err := s.authorize(r.GetUserId()); err != nil {
		return nil, err
	}
	if r.GetExecutionId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "invalid execution id")
	}
	var cancelled bool
	if err := s.Store.Pool.QueryRow(ctx, query("cancel_execution"), r.ExecutionId, r.UserId).Scan(&cancelled); err != nil {
		return nil, safeError(err)
	}
	if !cancelled {
		return nil, status.Error(codes.FailedPrecondition, "execution can no longer be cancelled")
	}
	return &pb.CancelExecutionResponse{}, nil
}

func (s *Server) ClaimDelivery(ctx context.Context, r *pb.ClaimDeliveryRequest) (*pb.ClaimDeliveryResponse, error) {
	if err := s.authorize(r.GetUserId()); err != nil {
		return nil, err
	}
	d, err := s.Store.Claim(ctx, r.UserId)
	return &pb.ClaimDeliveryResponse{Delivery: d}, safeError(err)
}
func (s *Server) CompleteDelivery(ctx context.Context, r *pb.CompleteDeliveryRequest) (*pb.CompleteDeliveryResponse, error) {
	if err := s.authorize(r.GetUserId()); err != nil {
		return nil, err
	}
	if _, err := uuid.Parse(r.GetLeaseToken()); err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid lease")
	}
	return &pb.CompleteDeliveryResponse{}, safeError(s.Store.Complete(ctx, r.UserId, r.DeliveryId, r.LeaseToken, r.Success))
}
func (s *Server) Poll(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out, err := s.Events.ReadEvents(ctx, &pb.ReadEventsRequest{Limit: 50})
	if err != nil {
		return err
	}
	for _, e := range out.Events {
		eventCtx := otel.GetTextMapPropagator().Extract(ctx, propagation.MapCarrier{"traceparent": e.Traceparent, "tracestate": e.Tracestate})
		if err = s.Store.ingest(eventCtx, e, time.Now().UTC(), s.Owner); err != nil {
			return err
		}
		if _, err = s.Events.AckEvent(eventCtx, &pb.AckEventRequest{Event: e}); err != nil {
			return err
		}
	}
	return nil
}
