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

// DirectoryChoices keeps namesakes separate. Repeated copies of one
// choice are harmless, but conflicting names for a single ID are ambiguous.
// Legacy choices without IDs stay available to the archive editor.
func DirectoryChoices(directory diaryreview.People, identities bool) []diaryreview.PersonChoice {
	choices := directory.Choices(identities)
	names := make(map[string]string, len(choices))
	for _, person := range choices {
		if previous, ok := names[person.ID]; ok && previous != person.Name {
			names[person.ID] = ""
		} else {
			names[person.ID] = person.Name
		}
	}
	out := choices[:0]
	for _, person := range choices {
		if person.ID != "" {
			if names[person.ID] == "" {
				continue
			}
			delete(names, person.ID)
		}
		out = append(out, person)
	}
	return out
}

func validDirectoryName(name string) bool {
	key := norm.NFC.String(strings.ToLower(name))
	return name != "" && utf8.ValidString(name) && !strings.ContainsFunc(name, unicode.IsControl) &&
		!strings.HasPrefix(name, "#") && name == norm.NFC.String(strings.Join(strings.Fields(name), " ")) &&
		utf8.RuneCountInString(name) <= 48 && utf8.RuneCountInString(key) <= 48
}

// PublishDirectory replaces the private Gallery's short-lived picker snapshot.
// Only current names with a unique canonical ID are eligible, never aliases,
// rename history, unresolved labels or diary content.
func (c *Client) PublishDirectory(ctx context.Context, directory diaryreview.People) error {
	err := c.publishDirectory(ctx, directory)
	if errors.Is(err, ErrMissing) {
		return nil // Older Gallery versions do not have this endpoint.
	}
	return err
}

func (c *Client) publishDirectory(ctx context.Context, directory diaryreview.People) error {
	choices := DirectoryChoices(directory, true)
	people := make([]directoryEntry, 0, len(choices))
	for _, person := range choices {
		id, name := person.ID, person.Name
		if !validKey(id) || !validDirectoryName(name) {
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
		return err
	}
	if !reply.Stored {
		return ErrUnavailable
	}
	return nil
}

// PublishCreatedPerson requires a live canonical choice and an acknowledged
// directory update before the mobile picker can use the new ID.
func (c *Client) PublishCreatedPerson(ctx context.Context, directory diaryreview.People, id, name string) error {
	if !validKey(id) || !validCardName(name) {
		return ErrInvalid
	}
	for _, person := range DirectoryChoices(directory, true) {
		if person.ID == id && person.Name == name {
			err := c.publishDirectory(ctx, directory)
			if errors.Is(err, ErrMissing) {
				return ErrUnavailable
			}
			return err
		}
	}
	return ErrConflict
}
