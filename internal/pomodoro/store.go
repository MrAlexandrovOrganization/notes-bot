// Package pomodoro stores the last explicit timer action for each Notes owner.
// Clients project automatic phase changes from the same absolute deadline.
package pomodoro

import (
	"context"
	_ "embed"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	//go:embed sql/prepare.sql
	prepare string
	//go:embed sql/version.sql
	version string
	//go:embed migrations/001.sql
	initial string
	//go:embed sql/read.sql
	read string
	//go:embed sql/create.sql
	create string
	//go:embed sql/update.sql
	update string

	ErrConflict = errors.New("pomodoro revision changed")
	errSchema   = errors.New("unsupported Pomodoro schema, check make migrate-pomodoro")
)

type Store struct{ Pool *pgxpool.Pool }

func (s Store) Migrate(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, prepare); err != nil {
			return err
		}
		var v int
		if err := tx.QueryRow(ctx, version).Scan(&v); err != nil {
			return err
		}
		switch v {
		case 0:
			_, err := tx.Exec(ctx, initial)
			return err
		case 1:
			return nil
		default:
			return errSchema
		}
	})
}

func (s Store) CheckSchema(ctx context.Context) error {
	var v int
	if err := s.Pool.QueryRow(ctx, version).Scan(&v); err != nil || v != 1 {
		return errSchema
	}
	return nil
}

type Snapshot struct {
	Revision int64  `json:"revision"`
	Timer    *Timer `json:"timer"`
}

func (s Store) Read(ctx context.Context, userID int64) (Snapshot, error) {
	var state Snapshot
	err := s.Pool.QueryRow(ctx, read, userID).Scan(&state.Revision, &state.Timer)
	if errors.Is(err, pgx.ErrNoRows) {
		return Snapshot{}, nil
	}
	return state, err
}

func (s Store) Save(ctx context.Context, userID, expected int64, timer Timer) (Snapshot, error) {
	var row pgx.Row
	if expected == 0 {
		row = s.Pool.QueryRow(ctx, create, userID, timer)
	} else {
		row = s.Pool.QueryRow(ctx, update, userID, timer, expected)
	}
	var state Snapshot
	err := row.Scan(&state.Revision, &state.Timer)
	if errors.Is(err, pgx.ErrNoRows) {
		return Snapshot{}, ErrConflict
	}
	return state, err
}
