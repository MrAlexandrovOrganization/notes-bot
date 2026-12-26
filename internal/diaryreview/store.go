// Package diaryreview records paragraph tags and daily answers for the Notes
// owner. The mobile handler checks the source revision before a new decision.
package diaryreview

import (
	"context"
	_ "embed"
	"errors"
	"regexp"
	"time"

	"github.com/google/uuid"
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
	daily string
	//go:embed sql/lock.sql
	lock string
	//go:embed sql/replay.sql
	replay string
	//go:embed sql/apply.sql
	apply string
	//go:embed sql/blocked.sql
	blocked string
	//go:embed sql/day_undo_target.sql
	dayUndoTarget string
	//go:embed sql/daily.sql
	latestDaily string

	ErrInvalid  = errors.New("invalid diary review action")
	ErrConflict = errors.New("diary review decision changed")
	errSchema   = errors.New("unsupported diary review schema, check make migrate-pomodoro")
	hash        = regexp.MustCompile("^[0-9a-f]{64}$")
)

type Store struct{ pool *pgxpool.Pool }

func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

func (s *Store) Migrate(ctx context.Context) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, prepare); err != nil {
			return err
		}
		var base, extension int
		if err := tx.QueryRow(ctx, version).Scan(&base, &extension); err != nil {
			return err
		}
		if base == 0 && extension == 0 {
			if _, err := tx.Exec(ctx, initial); err != nil {
				return err
			}
			base = 1
		}
		switch {
		case base == 1 && extension == 0:
			if _, err := tx.Exec(ctx, daily); err != nil {
				return err
			}
		case base == 1 && extension == 2:
		default:
			return errSchema
		}
		var v int
		if err := tx.QueryRow(ctx, peopleVersion).Scan(&v); err != nil {
			return err
		}
		if v == 0 {
			if _, err := tx.Exec(ctx, peopleMigration); err != nil {
				return err
			}
			v = 3
		}
		if v != 3 {
			return errSchema
		}
		if err := tx.QueryRow(ctx, metadataVersion).Scan(&v); err != nil {
			return err
		}
		if v == 0 {
			_, err := tx.Exec(ctx, metadataMigration)
			return err
		}
		if v != 4 {
			return errSchema
		}
		return nil
	})
}

func (s *Store) CheckSchema(ctx context.Context) error {
	var base, extension int
	if err := s.pool.QueryRow(ctx, version).Scan(&base, &extension); err != nil || base != 1 || extension != 2 {
		return errSchema
	}
	var v int
	if err := s.pool.QueryRow(ctx, peopleVersion).Scan(&v); err != nil || v != 3 {
		return errSchema
	}
	if err := s.pool.QueryRow(ctx, metadataVersion).Scan(&v); err != nil || v != 4 {
		return errSchema
	}
	return nil
}

type Action struct {
	Key      string `json:"key"`
	ID       string `json:"id"`
	Date     string `json:"date"`
	Revision string `json:"revision"`
	Kind     string `json:"kind,omitempty"`
	Op       string `json:"op"`
	Value    string `json:"value"`
	Target   string `json:"target"`
	Deferred bool   `json:"-"` // Set by Daily while a later action is active.
}

const (
	dateLayout = "02-Jan-2006"
	KindPeople = "people"
	KindPlaces = "places"
)

func validKey(key string) bool {
	id, err := uuid.Parse(key)
	return err == nil && id != uuid.Nil && id.String() == key
}

func parseDate(date string) (time.Time, bool) {
	day, err := time.Parse(dateLayout, date)
	return day, err == nil && day.Year() != 0 && day.Format(dateLayout) == date
}

func Validate(a Action) error {
	if _, ok := parseDate(a.Date); !ok || !validKey(a.Key) || !hash.MatchString(a.ID) || !hash.MatchString(a.Revision) {
		return ErrInvalid
	}
	if a.Kind != "" && a.Kind != KindPeople && a.Kind != KindPlaces {
		return ErrInvalid
	}
	switch a.Op {
	case "answer":
		if a.Target != "" {
			return ErrInvalid
		}
		switch a.Value {
		case "none", "unknown":
			return nil
		case "thought", "idea", "reflection", "coolstory":
			if a.Kind == "" {
				return nil
			}
		default:
			if a.Kind != "" && validDailyAnswer(a.Value) {
				return nil
			}
		}
	case "later":
		if a.Value == "" && a.Target == "" {
			return nil
		}
	case "undo":
		if a.Value == "" && validKey(a.Target) && a.Target != a.Key {
			return nil
		}
	}
	return ErrInvalid
}

func (a Action) args() []any {
	day, _ := parseDate(a.Date) // Validated before any query.
	return []any{a.Key, a.ID, day, a.Revision, a.Op, a.Value, a.Target, a.Kind}
}

// BindDayUndo resolves the immutable answer being cleared. Its card can predate
// the current text. EditDay still requires the latest key for a new undo.
func (s *Store) BindDayUndo(ctx context.Context, a Action) (Action, error) {
	if a.Kind == "" || a.Op != "undo" || Validate(a) != nil {
		return Action{}, ErrInvalid
	}
	day, _ := parseDate(a.Date)
	err := s.pool.QueryRow(ctx, dayUndoTarget, a.Target, day, a.Kind).Scan(&a.ID, &a.Revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return Action{}, ErrConflict
	}
	return a, err
}

// Replay recognizes an already committed action even after the underlying
// note changes or the decision has been undone. A reused key must match fully.
func (s *Store) Replay(ctx context.Context, a Action) (bool, error) {
	if err := Validate(a); err != nil {
		return false, err
	}
	var same bool
	err := s.pool.QueryRow(ctx, replay, a.args()...).Scan(&same)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !same {
		return false, ErrConflict
	}
	return true, nil
}

func (s *Store) Apply(ctx context.Context, a Action) error {
	return s.record(ctx, a, nil)
}

// EditDay replaces a daily answer only if expected is the latest action key.
// An empty expected means there is no history, even an undo counts as history.
// To clear a decision, undo its original card and revision.
func (s *Store) EditDay(ctx context.Context, a Action, expected string) error {
	if a.Kind == "" || a.Op != "answer" && a.Op != "undo" || expected != "" && !validKey(expected) {
		return ErrInvalid
	}
	if a.Op == "undo" && a.Target != expected {
		return ErrInvalid
	}
	return s.record(ctx, a, &expected)
}

func (s *Store) record(ctx context.Context, a Action, expected *string) error {
	if err := Validate(a); err != nil {
		return err
	}
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		// A separate statement sees commits made while this transaction waited.
		key := a.ID
		if a.Kind != "" {
			key = a.Date + ":" + a.Kind
		}
		if _, err := tx.Exec(ctx, lock, key); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, apply, append(a.args(), expected)...)
		if err == nil && tag.RowsAffected() == 1 && a.Kind == KindPeople && a.Op == "answer" && a.Value != "unknown" && a.Value != "none" {
			day, _ := parseDate(a.Date)
			_, err = tx.Exec(ctx, peopleEnqueue, a.Key, day, a.Value)
		}
		if err == nil && tag.RowsAffected() == 1 && a.Kind != "" {
			day, _ := parseDate(a.Date)
			_, err = tx.Exec(ctx, metadataEnqueue, day)
		}
		if err != nil || tag.RowsAffected() == 1 {
			return err
		}
		// A concurrent retry or a conflicting change may both insert zero rows.
		var same bool
		err = tx.QueryRow(ctx, replay, a.args()...).Scan(&same)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !same {
			return ErrConflict
		}
		return err
	})
}

// Blocked only returns active answers and deferrals less than 24 hours old.
func (s *Store) Blocked(ctx context.Context, ids []string) (map[string]bool, error) {
	result := map[string]bool{}
	if len(ids) == 0 {
		return result, nil
	}
	for _, id := range ids {
		if !hash.MatchString(id) {
			return nil, ErrInvalid
		}
	}
	rows, err := s.pool.Query(ctx, blocked, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		result[id] = true
	}
	return result, rows.Err()
}
