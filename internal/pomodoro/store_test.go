package pomodoro

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

func TestPostgresConcurrentTimers(t *testing.T) {
	dsn := os.Getenv("TEST_VOICE_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated local test database")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid local database configuration")
	}
	checkHost := func(host string) {
		if host != "localhost" && !net.ParseIP(host).IsLoopback() {
			t.Fatal("only loopback test databases allowed")
		}
	}
	checkHost(cfg.ConnConfig.Host)
	for _, fallback := range cfg.ConnConfig.Fallbacks {
		checkHost(fallback.Host)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	admin, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	defer admin.Close()
	schema := pgx.Identifier{"pomodoro_test_" + uuid.NewString()}.Sanitize()
	_, err = admin.Exec(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_, err := admin.Exec(cleanup, "DROP SCHEMA "+schema+" CASCADE")
		require.NoError(t, err)
	}()
	cfg = cfg.Copy()
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	defer pool.Close()
	s := Store{Pool: pool}
	require.Error(t, s.CheckSchema(ctx))
	require.NoError(t, s.Migrate(ctx))
	require.NoError(t, s.CheckSchema(ctx))
	var timer Timer
	require.NoError(t, json.Unmarshal([]byte(`{"durations":{"focus":25,"shortBreak":5,"longBreak":15,"cycle":4},"phase":"shortBreak","count":1,"automatic":true,"paused":10.25}`), &timer))
	require.True(t, timer.Valid())
	_, err = s.Save(ctx, 101, 5, timer)
	require.ErrorIs(t, err, ErrConflict)
	for rev := int64(0); rev < 2; rev++ {
		results := make(chan error, 8)
		for range cap(results) {
			go func() { _, err := s.Save(ctx, 101, rev, timer); results <- err }()
		}
		wins := 0
		for range cap(results) {
			if err := <-results; err != nil {
				require.ErrorIs(t, err, ErrConflict)
			} else {
				wins++
			}
		}
		require.Equal(t, 1, wins)
		require.NoError(t, s.Migrate(ctx))
		got, err := s.Read(ctx, 101)
		require.NoError(t, err)
		require.Equal(t, Snapshot{Revision: rev + 1, Timer: &timer}, got)
		other, err := s.Read(ctx, 102)
		require.NoError(t, err)
		require.Equal(t, Snapshot{}, other)
	}
}
