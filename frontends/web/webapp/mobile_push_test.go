package webapp

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	pb "notes-bot/proto/georeminders/v1"
)

type pushGeoClient struct {
	pb.GeoRemindersServiceClient
	register    *pb.RegisterPushDeviceRequest
	deletions   []*pb.DeletePushDeviceRequest
	deleteError error
}

func (c *pushGeoClient) RegisterPushDevice(_ context.Context, req *pb.RegisterPushDeviceRequest, _ ...grpc.CallOption) (*pb.RegisterPushDeviceResponse, error) {
	c.register = req
	return &pb.RegisterPushDeviceResponse{}, nil
}

func (c *pushGeoClient) DeletePushDevice(_ context.Context, req *pb.DeletePushDeviceRequest, _ ...grpc.CallOption) (*pb.DeletePushDeviceResponse, error) {
	c.deletions = append(c.deletions, req)
	return &pb.DeletePushDeviceResponse{}, c.deleteError
}

func TestMobilePushDeviceUsesAuthenticatedOwnerAndSession(t *testing.T) {
	app := testApp(t)
	app.Cfg.RootID = 101
	client := new(pushGeoClient)
	app.GeoReminders = client
	handler := app.NewMobileRouter()
	const path = "/mobile/v1/push-device"
	const registration = `{"token":"abcdef00","environment":"development"}`
	session := mobileSessionPrefix + newSessionID()
	expires := time.Now().Add(time.Hour).Truncate(time.Second)
	bearer := app.signSession(session, expires)

	require.Equal(t, http.StatusUnauthorized, mobileRequest(handler, http.MethodPut, path, "", registration).Code)
	require.Equal(t, http.StatusBadRequest, mobileRequest(handler, http.MethodPut, path, bearer, `{"user_id":999}`).Code)
	require.Nil(t, client.register)
	require.Equal(t, http.StatusNoContent, mobileRequest(handler, http.MethodPut, path, bearer, registration).Code)
	require.EqualValues(t, 101, client.register.GetUserId())
	require.Equal(t, session, client.register.GetSessionId())
	require.Equal(t, expires.UTC(), client.register.GetExpiresAt().AsTime())
	require.Equal(t, "development", client.register.GetEnvironment())
	require.Equal(t, http.StatusNoContent, mobileRequest(handler, http.MethodDelete, path, bearer, "").Code)
	require.Nil(t, client.deletions[0].GetRevokedUntil())

	client.deleteError = status.Error(codes.Unavailable, "temporarily unavailable")
	require.Equal(t, http.StatusServiceUnavailable, mobileRequest(handler, http.MethodDelete, "/mobile/v1/session", bearer, "").Code)
	client.deleteError = nil
	require.Equal(t, http.StatusOK, mobileRequest(handler, http.MethodDelete, "/mobile/v1/session", bearer, "").Code)
	require.Equal(t, session, client.deletions[2].GetSessionId())
	require.Equal(t, expires.UTC(), client.deletions[2].GetRevokedUntil().AsTime())
	require.Equal(t, http.StatusUnauthorized, mobileRequest(handler, http.MethodPut, path, bearer, registration).Code)
}
