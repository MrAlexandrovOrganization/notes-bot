package health

import (
	"context"
	_ "embed"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed sql/upsert.sql
var upsertSQL string

//go:embed sql/delete.sql
var deleteSQL string

//go:embed sql/check.sql
var checkSQL string

type Store struct{ pool *pgxpool.Pool }

const ComposeDatabase = "host=postgres-english port=5432 dbname=notes_health sslmode=disable connect_timeout=5"

func Open(ctx context.Context, dsn, source, password string) (*Store, error) {
	if (source != "apple" && source != "huawei") || password == "" {
		return nil, errors.New("invalid health database configuration")
	}
	// Dedicated local Compose connection, no tracing of query parameters.
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	cfg.ConnConfig.User = "health_" + source
	cfg.ConnConfig.Password = password
	cfg.MaxConns = 2
	cfg.MinConns = 0
	cfg.MaxConnIdleTime = time.Minute
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	var ready bool
	if err := pool.QueryRow(ctx, checkSQL, cfg.ConnConfig.User).Scan(&ready); err != nil || !ready {
		pool.Close()
		return nil, errors.New("health database unavailable or migration missing")
	}
	return &Store{pool}, nil
}

func (s *Store) Close() { s.pool.Close() }

func (s *Store) SaveApple(ctx context.Context, samples []Sample, deleted []string) error {
	if err := normalizeApple(samples, deleted, time.Now()); err != nil {
		return err
	}
	keys := make([]string, 0, len(deleted)*3)
	for _, id := range deleted {
		keys = append(keys, id, id+".distance", id+".energy")
	}
	return s.save(ctx, "apple", samples, keys)
}

func (s *Store) SaveHuawei(ctx context.Context, samples []Sample) error {
	now := time.Now()
	for _, sample := range samples {
		if !valid(sample, now) {
			return ErrInvalid
		}
	}
	return s.save(ctx, "huawei", samples, nil)
}

func (s *Store) DeleteHuawei(ctx context.Context, ids []string) error {
	for _, id := range ids {
		if !identifier.MatchString(id) {
			return ErrInvalid
		}
	}
	return s.save(ctx, "huawei", nil, ids)
}

func (s *Store) save(ctx context.Context, source string, samples []Sample, deleted []string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Flush in bounded chunks but commit the entire page atomically.
		for len(samples) > 0 {
			batch := &pgx.Batch{}
			n := min(len(samples), 250)
			for _, v := range samples[:n] {
				batch.Queue(upsertSQL, source, v.ID, v.Metric, v.Start, v.End, v.Value, units[v.Metric], v.Origin, v.Kind)
			}
			if err := tx.SendBatch(ctx, batch).Close(); err != nil {
				return err
			}
			samples = samples[n:]
		}
		if len(deleted) == 0 {
			return nil
		}
		_, err := tx.Exec(ctx, deleteSQL, source, deleted)
		return err
	})
}
