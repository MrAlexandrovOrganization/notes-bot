package diaryreview

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

func sample() Action {
	return Action{Key: uuid.NewString(), ID: strings.Repeat("a", 64), Date: "29-Feb-2024", Revision: strings.Repeat("b", 64), Op: "answer", Value: "idea"}
}

func undo(a Action) Action {
	a.Target, a.Key, a.Op, a.Value = a.Key, uuid.NewString(), "undo", ""
	return a
}

func TestValidate(t *testing.T) {
	for _, value := range []string{"thought", "idea", "reflection", "coolstory", "none", "unknown"} {
		a := sample()
		a.Value = value
		require.NoError(t, Validate(a))
		require.NoError(t, Validate(undo(a)))
	}
	for _, change := range []func(*Action){
		func(a *Action) { a.ID = strings.Repeat("A", 64) },
		func(a *Action) { a.Revision = "not a digest" },
		func(a *Action) { a.Key = "FFFFFFFF-FFFF-FFFF-FFFF-FFFFFFFFFFFF" },
		func(a *Action) { a.Key = uuid.Nil.String() },
		func(a *Action) { a.Date = "29-Feb-2023" },
		func(a *Action) { a.Date = "29-feb-2024" },
		func(a *Action) { a.Date = "1-Jan-2026" },
		func(a *Action) { a.Value = "arbitrary note text" },
		func(a *Action) { a.Op = "later" },
		func(a *Action) { a.Op = "undo"; a.Value = "" },
		func(a *Action) { a.Op = "undo"; a.Value = ""; a.Target = a.Key },
		func(a *Action) { a.Target = uuid.NewString() },
		func(a *Action) { a.Op = "text" },
	} {
		a := sample()
		change(&a)
		require.ErrorIs(t, Validate(a), ErrInvalid)
	}
}

// Each test owns a unique schema in an explicitly supplied local test DB.
func testStore(t *testing.T) *Store {
	t.Helper()
	dsn := os.Getenv("TEST_DIARY_REVIEW_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DIARY_REVIEW_DATABASE_URL to an isolated local PostgreSQL database")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	local := func(host string) bool {
		return host == "localhost" || net.ParseIP(host).IsLoopback() || filepath.IsAbs(host)
	}
	require.True(t, local(cfg.ConnConfig.Host))
	for _, f := range cfg.ConnConfig.Fallbacks {
		require.True(t, local(f.Host))
	}
	admin, err := pgxpool.NewWithConfig(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(admin.Close)
	schema := pgx.Identifier{"diary_review_" + strings.ReplaceAll(uuid.NewString(), "-", "")}.Sanitize()
	_, err = admin.Exec(t.Context(), "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		require.NoError(t, err)
	})
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return New(pool)
}

func TestMigration(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	require.ErrorIs(t, s.CheckSchema(ctx), errSchema)
	results := make(chan error, 4)
	for range 4 {
		go func() { results <- s.Migrate(ctx) }()
	}
	for range 4 {
		require.NoError(t, <-results)
	}
	require.NoError(t, s.CheckSchema(ctx))
	a := sample()
	require.NoError(t, s.Apply(ctx, a))
	require.NoError(t, s.Migrate(ctx))
	replayed, err := s.Replay(ctx, a)
	require.NoError(t, err)
	require.True(t, replayed)
	_, err = s.pool.Exec(ctx, "INSERT INTO mobile_diary_review_migrations(version) VALUES(2)")
	require.NoError(t, err)
	require.ErrorIs(t, s.Migrate(ctx), errSchema)
	require.ErrorIs(t, s.CheckSchema(ctx), errSchema)
}

func TestReplayUndoAndConflict(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	require.NoError(t, s.Migrate(ctx))
	a := sample()
	found, err := s.Replay(ctx, a)
	require.NoError(t, err)
	require.False(t, found)
	require.NoError(t, s.Apply(ctx, a))
	require.NoError(t, s.Apply(ctx, a))
	other := sample()
	other.Value = "none"
	require.ErrorIs(t, s.Apply(ctx, other), ErrConflict)
	other.Key = a.Key
	_, err = s.Replay(ctx, other)
	require.ErrorIs(t, err, ErrConflict)
	other.ID = strings.Repeat("c", 64)
	require.ErrorIs(t, s.Apply(ctx, other), ErrConflict)
	u := undo(a)
	wrong := u
	wrong.ID = other.ID
	require.ErrorIs(t, s.Apply(ctx, wrong), ErrConflict)
	wrong = u
	wrong.Revision = other.ID
	require.ErrorIs(t, s.Apply(ctx, wrong), ErrConflict)
	ids := []string{a.ID, other.ID, a.ID}
	blocked, err := s.Blocked(ctx, ids)
	require.NoError(t, err)
	require.Equal(t, map[string]bool{a.ID: true}, blocked)
	require.NoError(t, s.Apply(ctx, u))
	require.NoError(t, s.Apply(ctx, u))
	require.NoError(t, s.Apply(ctx, a))
	blocked, err = s.Blocked(ctx, ids)
	require.NoError(t, err)
	require.Empty(t, blocked)
	next := sample()
	next.Value = "unknown"
	require.NoError(t, s.Apply(ctx, next))
	require.ErrorIs(t, s.Apply(ctx, undo(a)), ErrConflict)
	require.ErrorIs(t, s.Apply(ctx, undo(u)), ErrConflict)
	blocked, err = s.Blocked(ctx, ids)
	require.NoError(t, err)
	require.True(t, blocked[a.ID])
}

func TestDeferral(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	require.NoError(t, s.Migrate(ctx))
	a := sample()
	a.Op, a.Value = "later", ""
	require.NoError(t, s.Apply(ctx, a))
	ids := []string{a.ID}
	blocked, err := s.Blocked(ctx, ids)
	require.NoError(t, err)
	require.True(t, blocked[a.ID])
	require.ErrorIs(t, s.Apply(ctx, sample()), ErrConflict)
	require.NoError(t, s.Apply(ctx, undo(a)))
	a.Key = uuid.NewString()
	require.NoError(t, s.Apply(ctx, a))
	_, err = s.pool.Exec(ctx, "UPDATE mobile_diary_review_actions SET created_at=now()-interval '24 hours' WHERE action_key=$1", a.Key)
	require.NoError(t, err)
	require.NoError(t, s.Apply(ctx, a))
	blocked, err = s.Blocked(ctx, ids)
	require.NoError(t, err)
	require.Empty(t, blocked)
	require.NoError(t, s.Apply(ctx, sample()))
	require.ErrorIs(t, s.Apply(ctx, undo(a)), ErrConflict)
}

func TestConcurrentRetries(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	require.NoError(t, s.Migrate(ctx))
	race := func(a, b Action) Action {
		t.Helper()
		start := make(chan struct{})
		type outcome struct {
			action Action
			err    error
		}
		results := make(chan outcome, 16)
		for i := range 16 {
			candidate := a
			if i%2 == 1 {
				candidate = b
			}
			go func() { <-start; results <- outcome{candidate, s.Apply(ctx, candidate)} }()
		}
		close(start)
		winners := map[Action]int{}
		for range 16 {
			r := <-results
			if r.err == nil {
				winners[r.action]++
			} else if !errors.Is(r.err, ErrConflict) {
				t.Fatal(r.err)
			}
		}
		require.Len(t, winners, 1)
		for winner, count := range winners {
			require.Equal(t, 8, count)
			return winner
		}
		t.Fatal("no winner")
		return Action{}
	}
	winner := race(sample(), sample())
	race(undo(winner), undo(winner))
	var count int
	require.NoError(t, s.pool.QueryRow(ctx, "SELECT count(*) FROM mobile_diary_review_actions").Scan(&count))
	require.Equal(t, 2, count)
}
