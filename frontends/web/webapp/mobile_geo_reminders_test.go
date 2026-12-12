package webapp

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "notes-bot/proto/georeminders/v1"
)

type mobileGeoClient struct {
	pb.GeoRemindersServiceClient
	rulesUser  int64
	eventsUser int64
}

func (c *mobileGeoClient) ListMobileRules(_ context.Context, req *pb.ListMobileRulesRequest, _ ...grpc.CallOption) (*pb.ListMobileRulesResponse, error) {
	c.rulesUser = req.GetUserId()
	return &pb.ListMobileRulesResponse{Rules: []*pb.MobileRule{{
		Id: 3, Title: "Тест", PlaceName: "Парк", Latitude: 45.125, Longitude: 39.5,
		RadiusM: 220, Transition: "entered", Repeat: "always",
	}}}, nil
}

func (c *mobileGeoClient) ListMobileEvents(_ context.Context, req *pb.ListMobileEventsRequest, _ ...grpc.CallOption) (*pb.ListMobileEventsResponse, error) {
	c.eventsUser = req.GetUserId()
	fired := time.Date(2026, 12, 12, 1, 0, 0, 400000000, time.UTC)
	return &pb.ListMobileEventsResponse{Events: []*pb.MobileEvent{{
		Id: 42, Title: "Тест", PlaceName: "Парк", Transition: "entered",
		FiredAt: timestamppb.New(fired), ExpiresAt: timestamppb.New(fired.Add(time.Minute)),
	}}}, nil
}

func TestMobileGeoRemindersUsesAuthenticatedOwner(t *testing.T) {
	app := testApp(t)
	app.Cfg.RootID = 101
	client := new(mobileGeoClient)
	app.GeoReminders = client
	handler := app.NewMobileRouter()
	const rules = "/mobile/v1/geo-reminders/rules"
	const events = "/mobile/v1/geo-reminders/events"
	token := app.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))

	require.Equal(t, http.StatusUnauthorized, mobileRequest(handler, http.MethodGet, rules, "", "").Code)
	require.Equal(t, http.StatusUnauthorized, mobileRequest(handler, http.MethodGet, events, "", "").Code)
	require.Zero(t, client.rulesUser)
	require.Zero(t, client.eventsUser)

	result := mobileRequest(handler, http.MethodGet, rules+"?user_id=999", token, "")
	require.Equal(t, http.StatusOK, result.Code)
	require.Equal(t, "no-store", result.Header().Get("Cache-Control"))
	require.JSONEq(t, `{"rules":[{"id":3,"title":"Тест","place_name":"Парк","latitude":45.125,"longitude":39.5,"radius_m":220,"transition":"entered","repeat":"always"}]}`, result.Body.String())
	require.EqualValues(t, 101, client.rulesUser)

	result = mobileRequest(handler, http.MethodGet, events+"?user_id=999", token, "")
	require.Equal(t, http.StatusOK, result.Code)
	require.Equal(t, "no-store", result.Header().Get("Cache-Control"))
	require.JSONEq(t, `{"events":[{"id":42,"title":"Тест","place_name":"Парк","transition":"entered","fired_at":"2026-12-12T01:00:00.4Z","expires_at":"2026-12-12T01:01:00.4Z"}]}`, result.Body.String())
	require.EqualValues(t, 101, client.eventsUser)
}
