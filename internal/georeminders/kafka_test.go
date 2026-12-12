package georeminders

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/protobuf/types/known/timestamppb"
	pb "notes-bot/proto/georeminders/v1"
	loc "notes-bot/proto/location/v1"
)

// The broker must be disposable: the test exercises the production topic and
// group names, including the first subscription of the optional channel.
func TestKafkaGeoNotifications(t *testing.T) {
	broker := os.Getenv("TEST_GEO_KAFKA_BROKER")
	if broker == "" {
		t.Skip("set TEST_GEO_KAFKA_BROKER to a dedicated loopback Kafka")
	}
	host, _, err := net.SplitHostPort(broker)
	require.NoError(t, err)
	require.True(t, net.ParseIP(host).IsLoopback(), "use an isolated loopback Kafka broker")
	store := testStore(t)
	ctx := t.Context()
	const owner int64 = 101

	place := &loc.Place{Id: uuid.NewString(), Name: "Парк", Version: 1}
	rule := &pb.Rule{PlaceId: place.Id, Title: "Прогулка", Transition: "entered", Repeat: "always"}
	require.NoError(t, validateRule(rule))
	require.NoError(t, store.Create(ctx, owner, rule, uuid.NewString()))
	_, err = store.Pool.Exec(ctx, "UPDATE geo_rules SET created_at=now()-interval '5 minutes'")
	require.NoError(t, err)
	now := time.Now()
	require.NoError(t, store.RegisterPushDevice(ctx, owner, "test-session", "aabb", "development", now.Add(time.Hour)))
	feed := &loc.ListEventsResponse{NextSequence: 1, Events: []*loc.PlaceEvent{{
		Sequence: 1, PlaceId: place.Id, PlaceVersion: 1, Transition: "entered",
		OccurredAt: timestamppb.New(now.Add(-time.Minute)), ConfirmedAt: timestamppb.New(now),
	}}}
	require.NoError(t, store.Apply(ctx, 0, feed, map[string]*loc.Place{place.Id: place}, now))

	pushes := make(chan apnsPayload, 2)
	sender := mockAPNS(t, func(req *http.Request) (*http.Response, error) {
		var payload apnsPayload
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			return nil, err
		}
		pushes <- payload
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	})
	workers, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	t.Cleanup(func() {
		cancel()
		wg.Wait()
	})
	log := zap.NewNop()
	wg.Go(func() { store.PublishNotifications(workers, broker, owner, log) })
	wg.Go(func() { store.ConsumeAPNS(workers, broker, owner, sender, log) })

	server := &Server{Store: store, Owner: owner, KafkaDelivery: true}
	request := &pb.ClaimDeliveryRequest{UserId: owner}
	select {
	case push := <-pushes:
		require.Equal(t, "geo_reminder", push.Kind)
		require.Equal(t, "Прогулка", push.APS.Alert.Title)
		require.Contains(t, push.APS.Alert.Body, "Парк")
	case <-time.After(45 * time.Second):
		t.Fatal("Kafka did not deliver the geofence notification to APNs")
	}
	result, err := server.ClaimDelivery(ctx, request)
	require.NoError(t, err)
	require.Nil(t, result.GetDelivery())

	wg.Go(func() { store.ConsumeTelegram(workers, broker, owner, log) })
	server.TelegramDelivery = true
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		result, err := server.ClaimDelivery(ctx, request)
		require.NoError(c, err)
		require.NotNil(c, result.GetDelivery())
		require.Equal(c, "Прогулка", result.GetDelivery().GetTitle())
	}, 45*time.Second, 300*time.Millisecond)
}
