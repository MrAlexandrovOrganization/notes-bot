package automations

import (
	"context"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"

	"notes-bot/internal/taskactions"
	pb "notes-bot/proto/automation/v1"
	loc "notes-bot/proto/location/v1"
	notifications "notes-bot/proto/notifications"
)

type WorkflowTasks interface {
	TaskStatus(ctx context.Context, date, id, text string) (pb.TaskStatus, error)
	ReminderTaskStatus(ctx context.Context, date string, reminderID int64) (pb.TaskStatus, error)
	CreateTask(ctx context.Context, date, title, taskID, requestID string) error
}

type WorkflowReminders interface {
	CreateReminder(ctx context.Context, userID int64, title string, fireAt time.Time, createTask bool, requestID string) (int64, error)
}

type WorkflowLocation interface {
	ListPlaces(context.Context, *loc.ListPlacesRequest, ...grpc.CallOption) (*loc.ListPlacesResponse, error)
	ListEvents(context.Context, *loc.ListEventsRequest, ...grpc.CallOption) (*loc.ListEventsResponse, error)
}

type WorkflowServer struct {
	pb.UnimplementedWorkflowsServiceServer
	Store           *Store
	Owner           int64
	Tasks           WorkflowTasks
	Reminders       WorkflowReminders
	ReminderSources ReminderReader
	Location        WorkflowLocation
	LocationToken   string
}

func (s *WorkflowServer) authorize(user int64) error {
	if s.Owner <= 0 || s.Owner != user {
		return status.Error(codes.PermissionDenied, "owner required")
	}
	return nil
}

func workflowAPIError(err error) error {
	if _, ok := status.FromError(err); ok {
		return err
	}
	return safeError(err)
}

func (s *WorkflowServer) SaveWorkflow(ctx context.Context, req *pb.SaveWorkflowRequest) (*pb.Workflow, error) {
	if err := s.authorize(req.GetUserId()); err != nil {
		return nil, err
	}
	if !validWorkflowUUID(req.GetRequestId()) || proto.Size(req.GetWorkflow()) > 128<<10 {
		return nil, status.Error(codes.InvalidArgument, "invalid workflow save request")
	}
	trigger, err := validateWorkflow(req.GetWorkflow())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	out, err := s.Store.saveWorkflow(ctx, s.Owner, req.GetRequestId(), req.GetWorkflow(), trigger, s.validateWorkflowTrigger)
	return out, workflowAPIError(err)
}

func (s *WorkflowServer) DeleteWorkflow(ctx context.Context, req *pb.DeleteWorkflowRequest) (*emptypb.Empty, error) {
	if err := s.authorize(req.GetUserId()); err != nil {
		return nil, err
	}
	if req.GetId() < 1 || req.GetRevision() < 1 {
		return nil, status.Error(codes.InvalidArgument, "invalid workflow revision")
	}
	if err := s.Store.deleteWorkflow(ctx, s.Owner, req.GetId(), req.GetRevision()); err != nil {
		return nil, workflowAPIError(err)
	}
	return &emptypb.Empty{}, nil
}

func (s *WorkflowServer) ListWorkflows(ctx context.Context, req *pb.ListWorkflowsRequest) (*pb.ListWorkflowsResponse, error) {
	if err := s.authorize(req.GetUserId()); err != nil {
		return nil, err
	}
	workflows, err := s.Store.listWorkflows(ctx, s.Owner)
	if err != nil {
		return nil, workflowAPIError(err)
	}
	return &pb.ListWorkflowsResponse{Workflows: workflows}, nil
}

func (s *WorkflowServer) ListWorkflowRuns(ctx context.Context, req *pb.ListWorkflowRunsRequest) (*pb.ListWorkflowRunsResponse, error) {
	if err := s.authorize(req.GetUserId()); err != nil {
		return nil, err
	}
	runs, err := s.Store.listWorkflowRuns(ctx, s.Owner)
	if err != nil {
		return nil, workflowAPIError(err)
	}
	return &pb.ListWorkflowRunsResponse{Runs: runs}, nil
}

func (s *WorkflowServer) outgoingLocation(ctx context.Context) context.Context {
	if s.LocationToken == "" {
		return ctx
	}
	return metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+s.LocationToken)
}

func (s *WorkflowServer) ListWorkflowPlaces(ctx context.Context, req *pb.ListWorkflowPlacesRequest) (*pb.ListWorkflowPlacesResponse, error) {
	if err := s.authorize(req.GetUserId()); err != nil {
		return nil, err
	}
	out := &pb.ListWorkflowPlacesResponse{}
	places, err := s.workflowPlaces(ctx)
	if err != nil {
		return nil, err
	}
	for _, place := range places {
		if validWorkflowUUID(place.GetId()) {
			out.Places = append(out.Places, &pb.WorkflowPlace{Id: place.GetId(), Name: place.GetName()})
		}
	}
	return out, nil
}

func (s *WorkflowServer) workflowPlaces(ctx context.Context) ([]*loc.Place, error) {
	if s.Location == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	places, err := s.Location.ListPlaces(s.outgoingLocation(ctx), &loc.ListPlacesRequest{})
	if err != nil {
		return nil, status.Error(codes.Unavailable, "places temporarily unavailable")
	}
	return places.GetPlaces(), nil
}

func (s *WorkflowServer) validateWorkflowTrigger(ctx context.Context, trigger *pb.WorkflowTrigger) error {
	if scheduled := trigger.GetReminderTaskStatus(); scheduled != nil {
		if s.ReminderSources == nil {
			return status.Error(codes.Unavailable, "reminders temporarily unavailable")
		}
		resp, err := s.ReminderSources.GetReminder(ctx, &notifications.GetReminderRequest{
			UserId: s.Owner, ReminderId: scheduled.GetReminderId(),
		})
		if status.Code(err) == codes.NotFound {
			return status.Error(codes.InvalidArgument, "reminder trigger references a removed reminder")
		}
		if err != nil {
			return status.Error(codes.Unavailable, "reminders temporarily unavailable")
		}
		reminder := resp.GetReminder()
		if reminder.GetId() != scheduled.GetReminderId() || reminder.GetUserId() != s.Owner {
			return status.Error(codes.InvalidArgument, "reminder trigger references a removed reminder")
		}
		if !reminder.GetCreateTask() || !taskactions.ValidTitle(reminder.GetTitle()) {
			return status.Error(codes.InvalidArgument, "reminder trigger requires a reminder that creates tasks")
		}
		return nil
	}
	p := trigger.GetPlace()
	if p == nil {
		return nil
	}
	if s.Location == nil {
		return status.Error(codes.FailedPrecondition, "location service is not configured")
	}
	places, err := s.workflowPlaces(ctx)
	if err != nil {
		return err
	}
	for _, place := range places {
		if place.GetId() == p.GetPlaceId() {
			return nil
		}
	}
	return status.Error(codes.InvalidArgument, "place trigger references a removed place")
}
