package galleryreview

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"notes-bot/internal/diaryreview"
)

type directoryEntry struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// PublishDirectory replaces the private Gallery's short-lived picker snapshot.
// Only current names with a unique canonical ID are eligible, never aliases,
// rename history, unresolved labels or diary content.
func (c *Client) PublishDirectory(ctx context.Context, directory diaryreview.People) error {
	ids, names := map[string]int{}, map[string]int{}
	for _, name := range directory.Names {
		ids[directory.IDs[name]]++
		names[norm.NFC.String(strings.ToLower(name))]++
	}
	people := make([]directoryEntry, 0, len(directory.Names))
	for _, name := range directory.Names {
		id := directory.IDs[name]
		key := norm.NFC.String(strings.ToLower(name))
		if !validKey(id) || ids[id] != 1 || names[key] != 1 || name == "" ||
			!utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) ||
			strings.HasPrefix(name, "#") || name != norm.NFC.String(strings.Join(strings.Fields(name), " ")) ||
			utf8.RuneCountInString(name) > 48 || utf8.RuneCountInString(key) > 48 {
			continue
		}
		people = append(people, directoryEntry{ID: id, Name: name})
	}
	body, err := json.Marshal(struct {
		People []directoryEntry `json:"people"`
	}{people})
	if err != nil {
		return ErrInvalid
	}
	var reply struct {
		Stored bool `json:"stored"`
	}
	if err := c.json(ctx, "people/directory", body, &reply); err != nil {
		if errors.Is(err, ErrMissing) {
			return nil // Older Gallery versions do not have this endpoint.
		}
		return err
	}
	if !reply.Stored {
		return ErrUnavailable
	}
	return nil
}
