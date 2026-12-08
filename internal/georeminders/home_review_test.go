package georeminders

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "notes-bot/proto/georeminders/v1"
	loc "notes-bot/proto/location/v1"
)

type homeReviewLocationClient struct {
	loc.GeofencesServiceClient
	t      *testing.T
	update *loc.UpdateHomeReviewEpisodeRequest
}

func (c *homeReviewLocationClient) UpdateHomeReviewEpisode(ctx context.Context, req *loc.UpdateHomeReviewEpisodeRequest, _ ...grpc.CallOption) (*loc.UpdateHomeReviewEpisodeResponse, error) {
	c.t.Helper()
	md, _ := metadata.FromOutgoingContext(ctx)
	require.Equal(c.t, []string{"Bearer synthetic-location-token"}, md.Get("authorization"))
	_, hasDeadline := ctx.Deadline()
	require.True(c.t, hasDeadline)
	c.update = req
	return &loc.UpdateHomeReviewEpisodeResponse{Episode: &loc.HomeReviewEpisode{Id: req.GetEpisodeId(), Revision: req.GetExpectedRevision() + 1}}, nil
}

func TestHomeReviewDecisionIsOwnerOnlyAndKeepsMeasurementTime(t *testing.T) {
	client := &homeReviewLocationClient{t: t}
	server := &Server{Owner: 101, Token: "synthetic-location-token", Location: client}
	change := &loc.UpdateHomeReviewEpisodeRequest{
		EpisodeId: 7, ExpectedRevision: 11, Decision: "away",
		ExitAt: timestamppb.New(time.Date(2026, 12, 9, 15, 7, 0, 0, time.UTC)),
	}
	_, err := server.UpdateHomeReviewEpisode(t.Context(), &pb.UpdateHomeReviewEpisodeRequest{UserId: 202, Request: change})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	require.Nil(t, client.update)

	reply, err := server.UpdateHomeReviewEpisode(t.Context(), &pb.UpdateHomeReviewEpisodeRequest{UserId: 101, Request: change})
	require.NoError(t, err)
	require.Same(t, change, client.update)
	require.EqualValues(t, 12, reply.GetEpisode().GetRevision())
}

func TestHomeReviewReadAndDeliveryRequireOwner(t *testing.T) {
	server := &Server{Owner: 101}
	_, err := server.ListHomeReviewEpisodes(t.Context(), &pb.ListHomeReviewEpisodesRequest{UserId: 202})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = server.GetHomeReviewEpisode(t.Context(), &pb.GetHomeReviewEpisodeRequest{UserId: 202})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = server.ClaimHomeReviewNotification(t.Context(), &pb.ClaimHomeReviewNotificationRequest{UserId: 202})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = server.CompleteHomeReviewNotification(t.Context(), &pb.CompleteHomeReviewNotificationRequest{UserId: 202})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
}
