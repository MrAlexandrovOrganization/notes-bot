package commandstore

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"notes-bot/internal/commanddraft"
)

func TestPostgresCommandDecisions(t *testing.T) {
	dsn := os.Getenv("TEST_VOICE_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated local test database")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid local database configuration")
	}
	checkHost := func(host string) {
		if !filepath.IsAbs(host) && host != "localhost" && !net.ParseIP(host).IsLoopback() {
			t.Fatal("only local socket or loopback test databases allowed")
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
	schema := pgx.Identifier{"command_test_" + uuid.NewString()}.Sanitize()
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
	recording := Recording{ID: uuid.NewString(), Index: 1, Count: 3}
	audio := []byte("0000ftypM4A ")
	require.ErrorIs(t, s.SavePart(ctx, recording, audio, "gap"), ErrIncomplete)
	for i, words := range []string{"Напомни завтра", "", "купить хлеб"} {
		recording.Index = i
		require.NoError(t, s.SavePart(ctx, recording, audio, words))
		require.NoError(t, s.SavePart(ctx, recording, audio, "retry"))
		found, e := s.HasPart(ctx, recording)
		require.NoError(t, e)
		require.True(t, found)
		if i < 2 {
			_, e = s.Transcript(ctx, recording)
			require.ErrorIs(t, e, ErrIncomplete)
		}
	}
	text, e := s.Transcript(ctx, recording)
	require.NoError(t, e)
	require.Equal(t, "Напомни завтра купить хлеб", text)
	d := commanddraft.Parse(text, time.Now(), 0)
	require.NoError(t, s.Create(ctx, recording.ID, text, nil, d))
	require.ErrorIs(t, s.Create(ctx, recording.ID, text, nil, d), ErrExists)
	require.NoError(t, s.Migrate(ctx))
	preview := uuid.NewString()
	candidate := commanddraft.Draft{Kind: "complete_task", Date: "2027-01-01", Selection: "key", Candidates: []commanddraft.Candidate{{Key: "key", Title: "Купить хлеб", Index: 3, Revision: "original"}}}
	require.NoError(t, s.Create(ctx, preview, "закрой задачу про хлеб", nil, candidate))
	saved, err := s.Proposal(ctx, preview)
	require.NoError(t, err)
	require.Equal(t, candidate, saved)
	id := uuid.NewString()
	proposed := commanddraft.Draft{Kind: "task", Date: "2027-01-01", Title: "хлеб"}
	final := proposed
	final.Title = "сыр"
	_, err = s.Decide(ctx, id, true, final)
	require.ErrorIs(t, err, ErrNotFound)
	require.NoError(t, s.Create(ctx, id, "купить хлеб", nil, proposed))
	require.NoError(t, s.Migrate(ctx))
	type answer struct {
		state string
		err   error
	}
	results := make(chan answer, 8)
	for range cap(results) {
		go func() { state, err := s.Decide(ctx, id, true, final); results <- answer{state, err} }()
	}
	wins := 0
	for range cap(results) {
		result := <-results
		require.NoError(t, result.err)
		if result.state == "claimed" {
			wins++
		} else {
			require.Equal(t, "applying", result.state)
		}
	}
	require.Equal(t, 1, wins)
	require.NoError(t, s.Finish(ctx, id, true))
	check := func(id string, accept bool, d commanddraft.Draft, want string) {
		t.Helper()
		got, err := s.Decide(ctx, id, accept, d)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	check(id, true, final, "applied")
	check(id, true, proposed, "conflict")
	check(id, false, commanddraft.Draft{}, "conflict")
	rejected := uuid.NewString()
	require.NoError(t, s.Create(ctx, rejected, "купить хлеб", []byte("0000ftypM4A "), proposed))
	for range 2 {
		check(rejected, false, commanddraft.Draft{}, "rejected")
	}
	check(rejected, true, final, "conflict")
	require.ErrorIs(t, s.Finish(ctx, rejected, true), ErrNotFound)
	failed := uuid.NewString()
	require.NoError(t, s.Create(ctx, failed, "купить хлеб", nil, proposed))
	check(failed, true, final, "claimed")
	require.NoError(t, s.Finish(ctx, failed, false))
	check(failed, true, final, "failed")
	reminder := uuid.NewString()
	on, off := true, false
	suggestion := commanddraft.Draft{Kind: "reminder", Date: "2099-01-01", Time: "12:00", Title: "хлеб", CreateTask: &on}
	require.NoError(t, s.Create(ctx, reminder, "напомни про хлеб", nil, suggestion))
	changed := suggestion
	changed.CreateTask = &off
	check(reminder, true, changed, "claimed")
	require.NoError(t, s.Finish(ctx, reminder, true))
	check(reminder, true, changed, "applied")
	check(reminder, true, suggestion, "conflict")
	original, err := s.Proposal(ctx, reminder)
	require.NoError(t, err)
	require.Equal(t, suggestion, original)
}
