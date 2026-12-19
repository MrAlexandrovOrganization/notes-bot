// Package commandstore persists private mobile command examples and single-use decisions.
package commandstore

import (
	"context"
	_ "embed"
	"errors"
	"notes-bot/internal/commanddraft"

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
	//go:embed migrations/002.sql
	parts string
	//go:embed sql/create.sql
	create string
	//go:embed sql/claim.sql
	claim string
	//go:embed sql/state.sql
	state string
	//go:embed sql/finish.sql
	finish      string
	ErrExists   = errors.New("preview exists")
	ErrNotFound = errors.New("preview not found")
	errSchema   = errors.New("unsupported command schema")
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
			if _, err := tx.Exec(ctx, initial); err != nil {
				return err
			}
			fallthrough
		case 1:
			_, err := tx.Exec(ctx, parts)
			return err
		case 2:
			return nil
		default:
			return errSchema
		}
	})
}

func (s Store) CheckSchema(ctx context.Context) error {
	var v int
	if err := s.Pool.QueryRow(ctx, version).Scan(&v); err != nil || v != 2 {
		return errSchema
	}
	return nil
}

func (s Store) Create(ctx context.Context, id, text string, audio []byte, d commanddraft.Draft) error {
	source := d.Recognizer
	if source == "" {
		source = "rules-v1"
	}
	tag, err := s.Pool.Exec(ctx, create, id, text, audio, source, d)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrExists
	}
	return err
}
func (s Store) Decide(ctx context.Context, id string, accept bool, d commanddraft.Draft) (string, error) {
	tag, err := s.Pool.Exec(ctx, claim, id, accept, d)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 1 {
		if accept {
			return "claimed", nil
		}
		return "rejected", nil
	}
	var current string
	err = s.Pool.QueryRow(ctx, state, id, accept, d).Scan(&current)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return current, err
}
func (s Store) Finish(ctx context.Context, id string, ok bool) error {
	tag, err := s.Pool.Exec(ctx, finish, id, ok)
	if err == nil && tag.RowsAffected() != 1 {
		return ErrNotFound
	}
	return err
}

//go:embed sql/proposal.sql
var proposal string

// Proposal is immutable. A decision can only select a task shown in this preview.
func (s Store) Proposal(ctx context.Context, id string) (commanddraft.Draft, error) {
	var d commanddraft.Draft
	err := s.Pool.QueryRow(ctx, proposal, id).Scan(&d)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNotFound
	}
	return d, err
}
