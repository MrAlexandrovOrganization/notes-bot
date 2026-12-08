package georeminders

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "notes-bot/proto/georeminders/v1"
	loc "notes-bot/proto/location/v1"
)

func (s *Server) ListHomeReviewEpisodes(ctx context.Context, req *pb.ListHomeReviewEpisodesRequest) (*loc.ListHomeReviewEpisodesResponse, error) {
	if err := s.authorize(req.GetUserId()); err != nil {
		return nil, err
	}
	ctx, cancel := s.outgoing(ctx)
	defer cancel()
	request := req.GetRequest()
	if request == nil {
		request = &loc.ListHomeReviewEpisodesRequest{}
	}
	result, err := s.Location.ListHomeReviewEpisodes(ctx, request)
	return result, safeError(err)
}

func (s *Server) GetHomeReviewEpisode(ctx context.Context, req *pb.GetHomeReviewEpisodeRequest) (*loc.GetHomeReviewEpisodeResponse, error) {
	if err := s.authorize(req.GetUserId()); err != nil {
		return nil, err
	}
	if req.GetRequest() == nil {
		return nil, status.Error(codes.InvalidArgument, "review episode required")
	}
	ctx, cancel := s.outgoing(ctx)
	defer cancel()
	result, err := s.Location.GetHomeReviewEpisode(ctx, req.GetRequest())
	return result, safeError(err)
}

func (s *Server) UpdateHomeReviewEpisode(ctx context.Context, req *pb.UpdateHomeReviewEpisodeRequest) (*loc.UpdateHomeReviewEpisodeResponse, error) {
	if err := s.authorize(req.GetUserId()); err != nil {
		return nil, err
	}
	if req.GetRequest() == nil {
		return nil, status.Error(codes.InvalidArgument, "review decision required")
	}
	ctx, cancel := s.outgoing(ctx)
	defer cancel()
	result, err := s.Location.UpdateHomeReviewEpisode(ctx, req.GetRequest())
	return result, safeError(err)
}

func (s *Server) ClaimHomeReviewNotification(ctx context.Context, req *pb.ClaimHomeReviewNotificationRequest) (*loc.ClaimHomeReviewNotificationResponse, error) {
	if err := s.authorize(req.GetUserId()); err != nil {
		return nil, err
	}
	ctx, cancel := s.outgoing(ctx)
	defer cancel()
	result, err := s.Location.ClaimHomeReviewNotification(ctx, &loc.ClaimHomeReviewNotificationRequest{})
	return result, safeError(err)
}

func (s *Server) CompleteHomeReviewNotification(ctx context.Context, req *pb.CompleteHomeReviewNotificationRequest) (*loc.CompleteHomeReviewNotificationResponse, error) {
	if err := s.authorize(req.GetUserId()); err != nil {
		return nil, err
	}
	if req.GetRequest() == nil {
		return nil, status.Error(codes.InvalidArgument, "notification lease required")
	}
	ctx, cancel := s.outgoing(ctx)
	defer cancel()
	result, err := s.Location.CompleteHomeReviewNotification(ctx, req.GetRequest())
	return result, safeError(err)
}
