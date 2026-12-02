package notifications

import (
	"context"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "notes-bot/proto/notifications"
)

func TestScheduleReminderOnceRejectsInvalidRequestBeforeDatabase(t *testing.T) {
	server := NewNotificationsServer(nil, &Config{})
	valid := &pb.ScheduleReminderOnceRequest{
		UserId: 31, Title: "Synthetic reminder", FireAt: timestamppb.Now(), RequestId: uuid.NewString(),
	}
	for _, change := range []func(*pb.ScheduleReminderOnceRequest){
		func(req *pb.ScheduleReminderOnceRequest) { req.UserId = 0 },
		func(req *pb.ScheduleReminderOnceRequest) { req.Title = "" },
		func(req *pb.ScheduleReminderOnceRequest) { req.FireAt = nil },
		func(req *pb.ScheduleReminderOnceRequest) { req.RequestId = uuid.Nil.String() },
	} {
		req := proto.CloneOf(valid)
		change(req)
		_, err := server.ScheduleReminderOnce(t.Context(), req)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
}

func TestScheduleReminderOnceUsesOrdinaryReminderAndPreventsDuplicates(t *testing.T) {
	ctx := t.Context()
	pool := reminderScheduleTestPool(t)
	require.NoError(t, EnsureSchema(ctx, pool))
	const owner = 31
	legacy, err := CreateReminder(ctx, pool, owner, "Existing reminder", "once", nil, time.Now().Add(time.Hour), false)
	require.NoError(t, err)
	require.Error(t, CheckReminderSchedules(ctx, pool))
	require.NoError(t, MigrateReminderSchedules(ctx, pool))
	require.NoError(t, MigrateReminderSchedules(ctx, pool))
	require.NoError(t, CheckReminderSchedules(ctx, pool))
	loaded, err := GetReminder(ctx, pool, legacy.ID, owner)
	require.NoError(t, err)
	require.Equal(t, legacy.Title, loaded.Title)

	server := NewNotificationsServer(pool, &Config{})
	req := &pb.ScheduleReminderOnceRequest{
		UserId: owner, Title: "Check the list", FireAt: timestamppb.New(time.Now().Add(-time.Minute).Truncate(time.Microsecond)),
		CreateTask: true, RequestId: uuid.NewString(),
	}
	var wg sync.WaitGroup
	var results [2]*pb.ReminderResponse
	var failures [2]error
	for i := range results {
		wg.Go(func() { results[i], failures[i] = server.ScheduleReminderOnce(ctx, req) })
	}
	wg.Wait()
	for i := range results {
		require.NoError(t, failures[i])
		require.True(t, results[i].GetSuccess())
	}
	reminderID := results[0].GetReminder().GetId()
	require.Positive(t, reminderID)
	require.Equal(t, reminderID, results[1].GetReminder().GetId())
	listed, err := ListReminders(ctx, pool, owner)
	require.NoError(t, err)
	require.Len(t, listed, 2)
	due, err := GetDueReminders(ctx, pool)
	require.NoError(t, err)
	require.Len(t, due, 1)
	require.Equal(t, reminderID, due[0].ID)
	require.Equal(t, req.Title, due[0].Title)
	require.True(t, due[0].CreateTask)
	require.Equal(t, "once", due[0].ScheduleType)
	require.Equal(t, req.FireAt.AsTime(), due[0].NextFireAt.UTC())

	postponed := time.Now().Add(time.Hour).Truncate(time.Microsecond)
	found, err := SetNextFireAt(ctx, pool, reminderID, owner, postponed)
	require.NoError(t, err)
	require.True(t, found)
	result, err := server.ScheduleReminderOnce(ctx, req)
	require.NoError(t, err)
	require.Equal(t, postponed.UTC(), result.GetReminder().GetNextFireAt().AsTime())
	found, err = DeleteReminder(ctx, pool, reminderID, owner)
	require.NoError(t, err)
	require.True(t, found)
	result, err = server.ScheduleReminderOnce(ctx, req)
	require.NoError(t, err)
	require.False(t, result.GetReminder().GetIsActive())

	changed := proto.CloneOf(req)
	changed.FireAt = timestamppb.New(req.FireAt.AsTime().Add(time.Nanosecond))
	_, err = server.ScheduleReminderOnce(ctx, changed)
	require.Equal(t, codes.AlreadyExists, status.Code(err))
	changed.UserId++
	result, err = server.ScheduleReminderOnce(ctx, changed)
	require.NoError(t, err)
	require.NotEqual(t, reminderID, result.GetReminder().GetId())
	changed.RequestId = uuid.NewString()
	changed.FireAt = timestamppb.New(time.Now().Add(-maxReminderOverdue - time.Hour))
	_, err = server.ScheduleReminderOnce(ctx, changed)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
}

func reminderScheduleTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_AUTOMATIONS_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_AUTOMATIONS_DATABASE_URL to a disposable loopback PostgreSQL")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	assertLoopback := func(host string) {
		ip := net.ParseIP(host)
		require.True(t, host == "localhost" || ip != nil && ip.IsLoopback())
	}
	assertLoopback(cfg.ConnConfig.Host)
	for _, fallback := range cfg.ConnConfig.Fallbacks {
		assertLoopback(fallback.Host)
	}
	require.Contains(t, []string{"automations_test", "voicejobs_test"}, cfg.ConnConfig.Database)
	admin, err := pgxpool.NewWithConfig(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(admin.Close)
	quoted := pgx.Identifier{"reminder_schedule_test_" + uuid.NewString()}.Sanitize()
	_, err = admin.Exec(t.Context(), "CREATE SCHEMA "+quoted)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := admin.Exec(ctx, "DROP SCHEMA "+quoted+" CASCADE")
		require.NoError(t, err)
	})
	cfg = cfg.Copy()
	cfg.ConnConfig.RuntimeParams["search_path"] = quoted
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
}
