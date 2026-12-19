package commandstore

import (
	"context"
	_ "embed"
	"errors"
	"strings"
)

type Recording struct {
	ID    string `json:"id"`
	Index int    `json:"index"`
	Count int    `json:"count"`
}

var (
	//go:embed sql/save_part.sql
	savePart string
	//go:embed sql/part_exists.sql
	partExists string
	//go:embed sql/transcript.sql
	transcript string
	//go:embed sql/expire_parts.sql
	expireParts   string
	ErrIncomplete = errors.New("incomplete command recording")
	ErrTooLong    = errors.New("command transcript too long")
)

func (s Store) HasPart(ctx context.Context, p Recording) (bool, error) {
	var found bool
	err := s.Pool.QueryRow(ctx, partExists, p.ID, p.Index, p.Count).Scan(&found)
	return found, err
}

func (s Store) SavePart(ctx context.Context, p Recording, data []byte, text string) error {
	if p.Index == 0 {
		if _, err := s.Pool.Exec(ctx, expireParts); err != nil {
			return err
		}
	}
	tag, err := s.Pool.Exec(ctx, savePart, p.ID, p.Index, p.Count, data, text)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		found, err := s.HasPart(ctx, p)
		if err != nil {
			return err
		}
		if !found {
			return ErrIncomplete
		}
	}
	return nil
}

// Stream text only. Never assemble the original audio in process memory.
func (s Store) Transcript(ctx context.Context, p Recording) (string, error) {
	rows, err := s.Pool.Query(ctx, transcript, p.ID, p.Count)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var out strings.Builder
	count := 0
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			return "", err
		}
		count++
		if text == "" {
			continue
		}
		if out.Len() > 0 {
			out.WriteByte(' ')
		}
		if out.Len()+len(text) > 512<<10 {
			return "", ErrTooLong
		}
		out.WriteString(text)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if count != p.Count {
		return "", ErrIncomplete
	}
	return out.String(), nil
}
