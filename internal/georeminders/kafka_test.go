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
	rule := &pb.Rule{PlaceId: place.Id, Title: "Прогулка", Transition: "entered", Repeat: "always", CreateTask: true}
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
	modernPublisher, stopModernPublisher := context.WithCancel(workers)
	defer stopModernPublisher()
	modernDone := make(chan struct{})
	wg.Go(func() {
		defer close(modernDone)
		store.PublishNotifications(modernPublisher, broker, owner, false, log)
	})
	wg.Go(func() { store.ConsumeAPNS(workers, broker, owner, sender, log) })
	wg.Go(func() { store.ConsumeMobileFeed(workers, broker, owner, log) })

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
	var moved *pb.Delivery
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		result, err := server.ClaimDelivery(ctx, request)
		require.NoError(c, err)
		require.NotNil(c, result.GetDelivery())
		require.Equal(c, "Прогулка", result.GetDelivery().GetTitle())
		moved = result.GetDelivery()
	}, 45*time.Second, 300*time.Millisecond)
	_, err = server.CompleteDelivery(ctx, &pb.CompleteDeliveryRequest{
		UserId: owner, DeliveryId: moved.Id, LeaseToken: moved.LeaseToken, Success: true,
	})
	require.NoError(t, err)
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		events, err := store.mobileEvents(ctx, owner)
		require.NoError(c, err)
		require.Len(c, events, 1)
		require.Equal(c, moved.Id, events[0].Id)
	}, 15*time.Second, 200*time.Millisecond)

	stopModernPublisher()
	<-modernDone
	transition := feed.Events[0]
	transition.Sequence = 2
	feed.NextSequence = 2
	require.NoError(t, store.Apply(ctx, 1, feed, map[string]*loc.Place{place.Id: place}, now))
	// Simulate a restart while a previous delivery is leased. A live lease
	// cannot be stolen, and the same row becomes eligible after expiry.
	leased, err := store.Claim(ctx, owner)
	require.NoError(t, err)
	require.NotNil(t, leased)
	restarted := &Server{Store: store, Owner: owner, KafkaDelivery: true}
	result, err = restarted.ClaimDelivery(ctx, request)
	require.NoError(t, err)
	require.Nil(t, result.GetDelivery())
	blocked, err := store.Claim(ctx, owner)
	require.NoError(t, err)
	require.Nil(t, blocked)
	_, err = store.Pool.Exec(ctx, "UPDATE geo_deliveries SET lease_until=now()-interval '1 second' WHERE id=$1", leased.Id)
	require.NoError(t, err)

	// Notes only: even running APNs and Telegram consumers must ignore this
	// event. The original delivery is acknowledged by the Kafka publisher.
	server = restarted
	result, err = server.ClaimDelivery(ctx, request)
	require.NoError(t, err)
	require.Nil(t, result.GetDelivery())
	mobilePublisher, stopMobilePublisher := context.WithCancel(workers)
	defer stopMobilePublisher()
	mobileDone := make(chan struct{})
	wg.Go(func() { defer close(mobileDone); store.PublishNotifications(mobilePublisher, broker, owner, true, log) })
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		out, err := server.ListMobileEvents(ctx, &pb.ListMobileEventsRequest{UserId: owner})
		require.NoError(c, err)
		require.Len(c, out.GetEvents(), 2)
		require.Equal(c, leased.Id, out.GetEvents()[0].Id)
		var sent bool
		require.NoError(c, store.Pool.QueryRow(ctx, "SELECT status='sent' FROM geo_deliveries WHERE event_sequence=2").Scan(&sent))
		require.True(c, sent)
	}, 15*time.Second, 200*time.Millisecond)
	stopMobilePublisher()
	<-mobileDone
	cursor, err := store.Cursor(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 2, cursor)
	var tasks int
	require.NoError(t, store.Pool.QueryRow(ctx, "SELECT count(*) FROM geo_task_executions WHERE event_sequence=2 AND status='pending'").Scan(&tasks))
	require.Equal(t, 1, tasks)
	server.TelegramDelivery = true
	server.KafkaDelivery = false
	result, err = server.ClaimDelivery(ctx, request)
	require.NoError(t, err)
	require.Nil(t, result.GetDelivery())

	transition.Sequence = 3
	feed.NextSequence = 3
	require.NoError(t, store.Apply(ctx, 2, feed, map[string]*loc.Place{place.Id: place}, now))
	wg.Go(func() { store.PublishMobileFeed(workers, broker, owner, log) })
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		events, err := store.mobileEvents(ctx, owner)
		require.NoError(c, err)
		require.Len(c, events, 3)
		require.Equal(c, moved.Id, events[2].Id)
	}, 15*time.Second, 200*time.Millisecond)

	// Legacy Telegram still owns its original delivery lease. The Kafka
	// feed-only record must not produce either of the push channel jobs.
	server.KafkaDelivery = false
	legacy, err := server.ClaimDelivery(ctx, request)
	require.NoError(t, err)
	require.NotNil(t, legacy.GetDelivery())
	require.Greater(t, legacy.GetDelivery().GetId(), moved.GetId())
	server.KafkaDelivery = true
	require.Never(t, func() bool {
		result, err := server.ClaimDelivery(ctx, request)
		return err != nil || result.GetDelivery() != nil || len(pushes) != 0
	}, 2*time.Second, 100*time.Millisecond)
}
