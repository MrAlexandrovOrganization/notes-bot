package diaryreview

import (
	"context"
	_ "embed"
	"encoding/json"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"notes-bot/internal/diarytext"
)

func validDailyAnswer(value string) bool {
	var names []string
	if !utf8.ValidString(value) || json.Unmarshal([]byte(value), &names) != nil || len(names) == 0 || len(names) > 50 {
		return false
	}
	for i, name := range names {
		if name == "" || strings.TrimSpace(name) != name || utf8.RuneCountInString(name) > 120 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return false
		}
		for _, other := range names[:i] {
			if strings.EqualFold(name, other) {
				return false
			}
		}
	}
	return validSurrogates(value)
}

// encoding/json silently replaces unpaired UTF-16 escapes. PostgreSQL jsonb
// rejects them, so reject those requests before attempting an insert.
func validSurrogates(value string) bool {
	var high bool
	for i := 0; i < len(value); i++ {
		if value[i] != '\\' || value[i+1] != 'u' {
			if high {
				return false
			}
			if value[i] == '\\' {
				i++ // Skip an escaped backslash or quote.
			}
			continue
		}
		// JSON syntax, including the four hex digits, was checked above.
		code, _ := strconv.ParseUint(value[i+2:i+6], 16, 16)
		if high != (code >= 0xDC00 && code <= 0xDFFF) {
			return false
		}
		high = code >= 0xD800 && code <= 0xDBFF
		i += 5
	}
	return !high
}

// Daily returns the latest action by date and kind across all source revisions.
// Missing pairs have no history. Undo and expired deferrals retain their keys
// so the day editor can distinguish an unchanged day from a concurrent edit.
func (s *Store) Daily(ctx context.Context, dates []string) (map[string]map[string]Action, error) {
	result := make(map[string]map[string]Action)
	if len(dates) == 0 {
		return result, nil
	}
	days := make([]time.Time, 0, len(dates))
	for _, date := range dates {
		day, ok := parseDate(date)
		if !ok {
			return nil, ErrInvalid
		}
		days = append(days, day)
	}
	rows, err := s.pool.Query(ctx, latestDaily, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var day time.Time
		var a Action
		if err := rows.Scan(&day, &a.Kind, &a.Key, &a.ID, &a.Revision, &a.Op, &a.Value, &a.Target, &a.Deferred); err != nil {
			return nil, err
		}
		a.Date = day.Format(dateLayout)
		if result[a.Date] == nil {
			result[a.Date] = make(map[string]Action)
		}
		result[a.Date][a.Kind] = a
	}
	return result, rows.Err()
}

//go:embed sql/place_history.sql
var placeHistory string

func (s *Store) PlaceHistory(ctx context.Context, date string) ([]diarytext.PlaceStat, error) {
	day, ok := parseDate(date)
	if !ok {
		return nil, ErrInvalid
	}
	rows, err := s.pool.Query(ctx, placeHistory, day)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []diarytext.PlaceStat
	for rows.Next() {
		var p diarytext.PlaceStat
		if err := rows.Scan(&p.Label, &p.Visits, &p.NearestDays, &p.SameWeekday); err != nil {
			return nil, err
		}
		result = append(result, p)
	}
	return result, rows.Err()
}
