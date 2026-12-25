package diaryreview

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"notes-bot/internal/diarymeta"
	"notes-bot/internal/personcard"
)

var (
	//go:embed migrations/004.sql
	metadataMigration string
	//go:embed sql/metadata_version.sql
	metadataVersion string
	//go:embed sql/metadata_enqueue.sql
	metadataEnqueue string
	//go:embed sql/metadata_snapshot.sql
	metadataSnapshot string
	//go:embed sql/metadata_stage.sql
	metadataStage string
	//go:embed sql/metadata_finish.sql
	metadataFinish string
	//go:embed sql/metadata_archive.sql
	metadataArchive string
	//go:embed sql/metadata_lock.sql
	metadataLock string
	//go:embed sql/metadata_remove.sql
	metadataRemove string
)

type DiaryVault interface {
	ReadDiaryMarkdown(context.Context, string) (string, string, error)
	ReplaceDiaryMarkdown(context.Context, string, string, string) error
}

type projection struct {
	day                 time.Time
	marks               diarymeta.Day
	applied, prepared   string
	original, projected string
}

func (p projection) date() string { return p.day.Format(dateLayout) }
func digest(raw string) string    { return fmt.Sprintf("%x", sha256.Sum256([]byte(raw))) }
func fingerprint(d diarymeta.Day) string {
	if d.People.Key == "" && d.Places.Key == "" {
		return ""
	}
	b, _ := json.Marshal(d)
	return digest(string(b))
}

func (p *projection) add(kind, key, op, value string, ordinal int, id, name string) error {
	f := &p.marks.People
	if kind == KindPlaces {
		f = &p.marks.Places
	}
	if f.Key == "" {
		f.Key = key
		switch {
		case op == "undo":
			f.State = "removed"
		case op == "later":
			f.State = "later"
		case value == "none" || value == "unknown":
			f.State = value
		default:
			f.State = "selected"
			if !validDailyAnswer(value) || json.Unmarshal([]byte(value), &f.Values) != nil {
				return ErrInvalid
			}
			f.IDs = make([]string, len(f.Values))
		}
	}
	if ordinal >= 0 && id != "" {
		if ordinal >= len(f.Values) {
			return ErrInvalid
		}
		f.IDs[ordinal] = id
		if personcard.ValidName(name) {
			f.Values[ordinal] = name
		}
	}
	return nil
}

// One statement captures decisions and identity bindings at one MVCC snapshot.
// Re-evaluating the digest also catches a rename without a new diary decision.
func (s *Store) projections(ctx context.Context, date, mode, batch string) ([]projection, error) {
	var day *time.Time
	if date != "" {
		d, ok := parseDate(date)
		if !ok {
			return nil, ErrInvalid
		}
		day = &d
	}
	rows, err := s.pool.Query(ctx, metadataSnapshot, day, mode, batch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var days []projection
	for rows.Next() {
		var p projection
		var kind, key, op, value, id, name string
		var ordinal int
		if err := rows.Scan(&p.day, &kind, &key, &op, &value, &p.applied, &p.prepared, &p.original, &p.projected, &ordinal, &id, &name); err != nil {
			return nil, err
		}
		if len(days) == 0 || days[len(days)-1].day != p.day {
			days = append(days, p)
		}
		if err := days[len(days)-1].add(kind, key, op, value, ordinal, id, name); err != nil {
			return nil, err
		}
	}
	return days, rows.Err()
}

func checkedPatch(raw string, marks diarymeta.Day) (string, error) {
	updated, err := diarymeta.Write(raw, marks)
	if err != nil {
		return "", err
	}
	actual, err := diarymeta.Read(updated)
	if err != nil || fingerprint(actual) != fingerprint(marks) {
		return "", ErrInvalid
	}
	before, err := diarymeta.Write(raw, diarymeta.Day{})
	if err != nil {
		return "", err
	}
	after, err := diarymeta.Write(updated, diarymeta.Day{})
	if err != nil || before != after {
		return "", ErrInvalid
	}
	return updated, nil
}

func (s *Store) SyncMetadata(ctx context.Context, v DiaryVault, date string) error {
	days, err := s.projections(ctx, date, "sync", "")
	if err != nil {
		return err
	}
	var problem error
	for _, p := range days {
		if err := ctx.Err(); err != nil {
			return err
		}
		if p.prepared == "" && p.applied == fingerprint(p.marks) {
			continue
		}
		if err := s.syncDay(ctx, v, p); err != nil {
			problem = err
		}
	}
	return problem
}

func (s *Store) syncDay(ctx context.Context, v DiaryVault, p projection) error {
	raw, rev, err := v.ReadDiaryMarkdown(ctx, p.date())
	if err != nil || rev == "missing" {
		return err
	}
	current, err := diarymeta.Read(raw)
	if err != nil {
		return err
	}
	have, want := fingerprint(current), fingerprint(p.marks)
	if have != want && have != p.applied && (p.prepared == "" || have != p.prepared) {
		return ErrConflict
	}
	updated, err := checkedPatch(raw, p.marks)
	if err != nil {
		return err
	}
	// Commit the intent before Core writes. If the reply is lost, either
	// known value is safe on the next pass, even after a subsequent edit.
	tag, err := s.pool.Exec(ctx, metadataStage, p.day, p.applied, p.prepared, have, want)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return s.writeProjection(ctx, v, p, raw, rev, updated, want, "")
}

func (s *Store) writeProjection(ctx context.Context, v DiaryVault, p projection, raw, rev, updated, want, rollback string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var batch string
		err := tx.QueryRow(ctx, metadataLock, p.day, want).Scan(&batch)
		if errors.Is(err, pgx.ErrNoRows) || rollback != "" && rollback != batch {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if raw != updated {
			if err := v.ReplaceDiaryMarkdown(ctx, p.date(), rev, updated); err != nil {
				return err
			}
		}
		if rollback != "" {
			_, err = tx.Exec(ctx, metadataRemove, p.day, rollback)
		} else {
			_, err = tx.Exec(ctx, metadataFinish, p.day, want)
		}
		return err
	})
}
