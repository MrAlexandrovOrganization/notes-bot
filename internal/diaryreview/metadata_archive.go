package diaryreview

import (
	"context"
	"fmt"
	"strings"

	"notes-bot/internal/diarymeta"
)

// Report contains no note content, names or dates. The token binds both
// revisions of every candidate, in calendar order, to this exact plan.
type MetadataReport struct {
	Days, People, Places, Absent, Unknown, Unbound int
	Token                                          string
}

func (r *MetadataReport) count(m diarymeta.Day) {
	r.Days++
	r.People += len(m.People.Values)
	r.Places += len(m.Places.Values)
	for _, id := range m.People.IDs {
		if id == "" {
			r.Unbound++
		}
	}
	for _, f := range []diarymeta.Field{m.People, m.Places} {
		switch f.State {
		case "none":
			r.Absent++
		case "unknown":
			r.Unknown++
		}
	}
}

func (s *Store) MetadataArchive(ctx context.Context, v DiaryVault, mode, token string) (MetadataReport, error) {
	var r MetadataReport
	if mode != "plan" && ((mode != "apply" && mode != "rollback") || !hash.MatchString(token)) {
		return r, ErrInvalid
	}
	days, err := s.projections(ctx, "", mode, token)
	if err != nil {
		return r, err
	}
	var manifest strings.Builder
	for i := range days {
		p := &days[i]
		raw, rev, err := v.ReadDiaryMarkdown(ctx, p.date())
		if err != nil {
			return r, err
		}
		if rev == "missing" || rev != digest(raw) {
			return r, ErrConflict
		}
		if mode == "rollback" {
			if rev != p.projected && rev != p.original {
				return r, ErrConflict
			}
		} else {
			have, err := diarymeta.Read(raw)
			if err != nil || fingerprint(have) != "" {
				return r, ErrConflict
			}
			updated, err := checkedPatch(raw, p.marks)
			if err != nil {
				return r, err
			}
			p.original, p.projected = rev, digest(updated)
		}
		fmt.Fprintln(&manifest, p.date(), p.original, p.projected)
		r.count(p.marks)
	}
	r.Token = digest(manifest.String())
	if mode == "plan" {
		return r, nil
	}
	if mode == "apply" && r.Token != token || len(days) == 0 {
		return r, ErrConflict
	}
	for _, p := range days {
		if err := s.applyArchiveDay(ctx, v, p, mode, token); err != nil {
			return r, err
		}
	}
	return r, nil
}

func (s *Store) applyArchiveDay(ctx context.Context, v DiaryVault, p projection, mode, token string) error {
	raw, rev, err := v.ReadDiaryMarkdown(ctx, p.date())
	if err != nil {
		return err
	}
	if mode == "rollback" {
		if rev != p.projected && rev != p.original {
			return ErrConflict
		}
		original, err := checkedPatch(raw, diarymeta.Day{})
		if err != nil || digest(original) != p.original {
			return ErrConflict
		}
		return s.writeProjection(ctx, v, p, raw, rev, original, p.prepared, token)
	}
	if rev != p.original {
		return ErrConflict
	}
	updated, err := checkedPatch(raw, p.marks)
	if err != nil || digest(updated) != p.projected {
		return ErrConflict
	}
	want := fingerprint(p.marks)
	tag, err := s.pool.Exec(ctx, metadataArchive, p.day, token, p.original, p.projected, want)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return s.writeProjection(ctx, v, p, raw, rev, updated, want, "")
}
