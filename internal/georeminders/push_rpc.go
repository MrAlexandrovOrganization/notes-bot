package georeminders

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	pb "notes-bot/proto/georeminders/v1"
)

func (s *Server) RegisterPushDevice(ctx context.Context, req *pb.RegisterPushDeviceRequest) (*pb.RegisterPushDeviceResponse, error) {
	if err := s.authorize(req.GetUserId()); err != nil {
		return nil, err
	}
	if !s.PushEnabled {
		return nil, status.Error(codes.Unavailable, "push delivery unavailable")
	}
	if err := req.GetExpiresAt().CheckValid(); err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid session expiry")
	}
	err := s.Store.RegisterPushDevice(ctx, req.UserId, req.SessionId, req.Token, req.Environment, req.ExpiresAt.AsTime())
	if errors.Is(err, ErrInvalidPushDevice) {
		return nil, status.Error(codes.InvalidArgument, "invalid push registration")
	}
	return &pb.RegisterPushDeviceResponse{}, safeError(err)
}

func (s *Server) DeletePushDevice(ctx context.Context, req *pb.DeletePushDeviceRequest) (*pb.DeletePushDeviceResponse, error) {
	if err := s.authorize(req.GetUserId()); err != nil {
		return nil, err
	}
	var err error
	if until := req.GetRevokedUntil(); until != nil {
		if err := until.CheckValid(); err != nil {
			return nil, status.Error(codes.InvalidArgument, "invalid revoke expiry")
		}
		err = s.Store.RevokePushDevice(ctx, req.UserId, req.SessionId, until.AsTime())
	} else {
		err = s.Store.DeletePushDevice(ctx, req.UserId, req.SessionId)
	}
	if errors.Is(err, ErrInvalidPushDevice) {
		return nil, status.Error(codes.InvalidArgument, "invalid push registration")
	}
	return &pb.DeletePushDeviceResponse{}, safeError(err)
}
