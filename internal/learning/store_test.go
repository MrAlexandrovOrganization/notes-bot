package learning

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

func TestIntervals(t *testing.T) {
	for _, tt := range []struct {
		grade      string
		prev, want int64
	}{
		{"again", 100 * day, 600}, {"hard", 0, day}, {"good", 0, 2 * day}, {"easy", 0, 4 * day},
		{"hard", 10 * day, 12 * day}, {"good", 2 * day, 4 * day}, {"easy", 4 * day, 12 * day},
		{"easy", 140 * day, 365 * day}, {"invalid", day, 0},
	} {
		require.Equal(t, tt.want, interval(tt.grade, tt.prev))
	}
}

func TestReviewLifecycle(t *testing.T) {
	dsn := os.Getenv("TEST_LEARNING_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_LEARNING_DATABASE_URL to an isolated database")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	defer pool.Close()
	owner := time.Now().UnixNano()
	s := New(pool, owner)
	now := time.Unix(1800000000, 0)
	s.now = func() time.Time { return now }
	require.NoError(t, s.Migrate(ctx))
	require.NoError(t, s.Migrate(ctx))
	require.NoError(t, s.CheckSchema(ctx))
	c := Card{ID: "stable", Deck: "A::B", Front: "2+2", Back: "4"}
	_, err = s.Import(ctx, []Card{c})
	require.NoError(t, err)
	op := Rating{ID: c.ID, Grade: "again", Key: uuid.NewString()}
	receipt, err := s.Rate(ctx, op)
	require.NoError(t, err)
	require.Equal(t, int64(1800000600), receipt.Due)
	op.Grade = "easy"
	_, err = s.Rate(ctx, op)
	require.ErrorIs(t, err, ErrConflict)
	op.Key = uuid.NewString()
	op.Revision = 1
	tooEarly, err := s.Rate(ctx, op)
	require.NoError(t, err)
	require.True(t, tooEarly.Superseded)
	now = now.Add(600 * time.Second)
	second, err := s.Rate(ctx, op)
	require.NoError(t, err)
	require.Equal(t, 2, second.Revision)
	require.Equal(t, now.Unix()+4*day, second.Due)
	c.Deck = "New"
	c.Back = "Четыре"
	_, err = s.Import(ctx, []Card{c})
	require.NoError(t, err)
	items, err := s.Library(ctx)
	require.NoError(t, err)
	require.Equal(t, []Entry{{Card: c, Progress: second.Progress}}, items)
	other, err := New(pool, owner+1).Library(ctx)
	require.NoError(t, err)
	require.Empty(t, other)
}
