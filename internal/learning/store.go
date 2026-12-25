// Package learning stores a single Notes owner's study library separately from
// the vault, English rounds and diary annotations. Reviews are append-only.
package learning

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	//go:embed sql/prepare.sql
	prepare string
	//go:embed migrations/001.sql
	initial string
	//go:embed sql/version.sql
	version string
	//go:embed sql/lock.sql
	lock string
	//go:embed sql/import.sql
	upsert string
	//go:embed sql/size.sql
	size string
	//go:embed sql/library.sql
	library string
	//go:embed sql/current.sql
	current string
	//go:embed sql/replay.sql
	replay string
	//go:embed sql/record.sql
	record string

	ErrLimit    = errors.New("learning library limit exceeded")
	ErrInvalid  = errors.New("invalid learning operation")
	ErrConflict = errors.New("learning operation key reused")
	errSchema   = errors.New("unsupported learning schema")
)

type Store struct {
	pool  *pgxpool.Pool
	owner int64
	now   func() time.Time
}

func New(pool *pgxpool.Pool, owner int64) *Store {
	return &Store{pool: pool, owner: owner, now: time.Now}
}

func (s *Store) Migrate(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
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

func (s *Store) CheckSchema(ctx context.Context) error {
	var v int
	if err := s.pool.QueryRow(ctx, version).Scan(&v); err != nil || v != 1 {
		return errSchema
	}
	return nil
}

type Card struct {
	ID     string   `json:"id"`
	Deck   string   `json:"deck"`
	Front  string   `json:"front"`
	Back   string   `json:"back"`
	Source string   `json:"source"`
	Tags   []string `json:"tags"`
}

type Progress struct {
	Revision int   `json:"revision"`
	Due      int64 `json:"due"`
}

type Entry struct {
	Card
	Progress
}

type Rating struct {
	Key      string `json:"key"`
	ID       string `json:"id"`
	Grade    string `json:"grade"`
	Revision int    `json:"revision"`
}

type Receipt struct {
	Progress
	Superseded bool `json:"superseded"`
}

func (s *Store) Library(ctx context.Context) ([]Entry, error) {
	rows, err := s.pool.Query(ctx, library, s.owner)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Entry, error) {
		var e Entry
		err := row.Scan(&e.Card, &e.Revision, &e.Due)
		return e, err
	})
}

// Serializing writes also protects the total library quota against concurrent
// imports. This mobile API serves one configured owner per installation.
func (s *Store) write(ctx context.Context, f func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lock); err != nil {
			return err
		}
		return f(tx)
	})
}

func (s *Store) Import(ctx context.Context, cards []Card) (int64, error) {
	data, err := json.Marshal(cards)
	if err != nil {
		return 0, err
	}
	var changed int64
	err = s.write(ctx, func(tx pgx.Tx) error {
		result, err := tx.Exec(ctx, upsert, s.owner, data)
		if err != nil {
			return err
		}
		var count, total int
		if err = tx.QueryRow(ctx, size, s.owner).Scan(&count, &total); err != nil {
			return err
		}
		if count > 10000 || total > 8<<20 {
			return ErrLimit
		}
		changed = result.RowsAffected()
		return nil
	})
	return changed, err
}

const day = 86400

func interval(grade string, previous int64) int64 {
	switch grade {
	case "again":
		return 600
	case "hard":
		return min(365*day, max(day, previous*6/5))
	case "good":
		return min(365*day, max(2*day, previous*2))
	case "easy":
		return min(365*day, max(4*day, previous*3))
	default:
		return 0
	}
}

func (s *Store) Rate(ctx context.Context, op Rating) (Receipt, error) {
	key, err := uuid.Parse(op.Key)
	if err != nil || key == uuid.Nil || key.String() != op.Key || op.ID == "" || op.Revision < 0 || interval(op.Grade, 0) == 0 {
		return Receipt{}, ErrInvalid
	}
	var result Receipt
	err = s.write(ctx, func(tx pgx.Tx) error {
		var previous int64
		err := tx.QueryRow(ctx, current, s.owner, op.ID).Scan(&result.Revision, &result.Due, &previous)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalid
		}
		if err != nil {
			return err
		}
		var prior Rating
		err = tx.QueryRow(ctx, replay, s.owner, key).Scan(&prior.ID, &prior.Revision, &prior.Grade)
		if err == nil {
			if prior.ID != op.ID || prior.Grade != op.Grade || prior.Revision-1 != op.Revision {
				return ErrConflict
			}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		now := s.now().Unix()
		if op.Revision != result.Revision || now < result.Due {
			result.Superseded = true
			return nil
		}
		next := interval(op.Grade, previous)
		result.Revision++
		result.Due = now + next
		_, err = tx.Exec(ctx, record, s.owner, op.ID, key, result.Revision, op.Grade, now, next, result.Due)
		return err
	})
	return result, err
}
