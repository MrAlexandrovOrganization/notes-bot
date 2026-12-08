package georeminders

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "notes-bot/proto/georeminders/v1"
	loc "notes-bot/proto/location/v1"
)

func (s *Server) ListZoneBlacklist(ctx context.Context, req *pb.ListZoneBlacklistRequest) (*loc.ListZoneBlacklistResponse, error) {
	if err := s.authorize(req.GetUserId()); err != nil {
		return nil, err
	}
	ctx, cancel := s.outgoing(ctx)
	defer cancel()
	result, err := s.Location.ListZoneBlacklist(ctx, &loc.ListZoneBlacklistRequest{})
	return result, safeError(err)
}

func (s *Server) SaveZoneBlacklistRule(ctx context.Context, req *pb.SaveZoneBlacklistRuleRequest) (*loc.SaveZoneBlacklistRuleResponse, error) {
	if err := s.authorize(req.GetUserId()); err != nil {
		return nil, err
	}
	if req.GetChange() == nil {
		return nil, status.Error(codes.InvalidArgument, "zone rule required")
	}
	ctx, cancel := s.outgoing(ctx)
	defer cancel()
	result, err := s.Location.SaveZoneBlacklistRule(ctx, req.GetChange())
	return result, safeError(err)
}

func (s *Server) AddZoneBlacklistException(ctx context.Context, req *pb.AddZoneBlacklistExceptionRequest) (*loc.AddZoneBlacklistExceptionResponse, error) {
	if err := s.authorize(req.GetUserId()); err != nil {
		return nil, err
	}
	if req.GetException() == nil {
		return nil, status.Error(codes.InvalidArgument, "zone exception required")
	}
	ctx, cancel := s.outgoing(ctx)
	defer cancel()
	result, err := s.Location.AddZoneBlacklistException(ctx, req.GetException())
	return result, safeError(err)
}
