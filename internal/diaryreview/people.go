package diaryreview

import (
	"context"
	_ "embed"
	"encoding/json"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/text/unicode/norm"

	"notes-bot/internal/personcard"
)

var (
	//go:embed migrations/003.sql
	peopleMigration string
	//go:embed sql/people_version.sql
	peopleVersion string
	//go:embed sql/people_enqueue.sql
	peopleEnqueue string
	//go:embed sql/people_gallery.sql
	peopleGallery string
	//go:embed sql/people_current.sql
	peopleCurrent string
	//go:embed sql/people_bind.sql
	peopleBind string
	//go:embed sql/people_read.sql
	peopleRead string
	//go:embed sql/people_save.sql
	peopleSave string
)

type PersonVault interface {
	PersonCards(context.Context) ([]personcard.Card, error)
	CreatePersonCard(context.Context, string, string, string) error
}

// Queue only the key. Gallery remains the authority on which tags are still
// active, unshared and owned by Notes. Never infer meetings from a photo.
func (s *Store) QueueGalleryPeople(ctx context.Context, key string, n int) error {
	if !validKey(key) || n < 1 || n > 50 {
		return ErrInvalid
	}
	_, err := s.pool.Exec(ctx, peopleGallery, key, n)
	return err
}

type selection struct {
	Gallery    bool
	Key        string
	Ordinal    int
	Label      string
	Day        *time.Time
	ID         string
	Create     bool
	SelectedID string
}

func savePerson(ctx context.Context, tx pgx.Tx, p identity) error {
	_, err := tx.Exec(ctx, peopleSave, p.ID, p.Name, p.Revision, p.Embedded, append([]string{}, p.Previous...))
	return err
}

func loadCatalog(ctx context.Context, tx pgx.Tx, vault PersonVault) (catalog, error) {
	rows, err := tx.Query(ctx, peopleRead)
	if err != nil {
		return catalog{}, err
	}
	saved, err := pgx.CollectRows(rows, pgx.RowToStructByPos[identity])
	if err != nil {
		return catalog{}, err
	}
	old := make(map[string]identity, len(saved))
	for _, p := range saved {
		old[p.ID] = p
	}
	cards, err := vault.PersonCards(ctx)
	if err != nil {
		return catalog{}, err
	}
	c := reconcile(cards, old)
	for id, p := range c.live {
		prev := old[id]
		if p.Name != prev.Name || p.Revision != prev.Revision || p.Embedded != prev.Embedded || !slices.Equal(p.Previous, prev.Previous) {
			if err := savePerson(ctx, tx, p); err != nil {
				return catalog{}, err
			}
		}
	}
	return c, nil
}

func (c *catalog) bind(ctx context.Context, tx pgx.Tx, vault PersonVault, item selection, create bool) (string, error) {
	if item.ID != "" {
		return item.ID, nil
	}
	id, occupied := c.find(item.Label)
	// A choice made against a cached directory survives a subsequent rename,
	// even when someone else has already taken the old display name.
	if item.SelectedID != "" {
		if _, ok := c.live[item.SelectedID]; !ok {
			return "", nil
		}
		id, occupied = item.SelectedID, true
	}
	if !occupied && create && item.Create && personcard.ValidName(item.Label) {
		// A lost acknowledgement followed by a rename must not create another
		// file. The same action and ordinal always request the same UUID.
		id = uuid.NewSHA1(uuid.MustParse(item.Key), []byte(strconv.FormatBool(item.Gallery)+":"+strconv.Itoa(item.Ordinal))).String()
		if _, ok := c.live[id]; !ok {
			name := norm.NFC.String(item.Label)
			date := ""
			if item.Day != nil {
				date = item.Day.Format(dateLayout)
			}
			if err := vault.CreatePersonCard(ctx, name, date, id); err != nil {
				return "", err
			}
			p := identity{ID: id, Name: name, Embedded: true}
			if err := savePerson(ctx, tx, p); err != nil {
				return "", err
			}
			c.add(p, nil)
			c.names = append(c.names, name)
		}
	}
	if id == "" {
		return "", nil
	}
	_, err := tx.Exec(ctx, peopleBind, item.Gallery, item.Key, item.Ordinal, id)
	return id, err
}

// ReadPersonDirectory is the read-only path for a missing Gallery picker.
// Never allocate an ID or infer a rename here. A legacy card must match the
// exact name and revision previously recorded by the normal background sync.
func (s *Store) ReadPersonDirectory(ctx context.Context, vault PersonVault) (People, error) {
	cards, err := vault.PersonCards(ctx)
	if err != nil {
		return People{}, err
	}
	rows, err := s.pool.Query(ctx, peopleRead)
	if err != nil {
		return People{}, err
	}
	saved, err := pgx.CollectRows(rows, pgx.RowToStructByPos[identity])
	if err != nil {
		return People{}, err
	}
	legacy := candidates{}
	for _, p := range saved {
		if !p.Embedded {
			legacy.claim(p.Name+"\x00"+p.Revision, p.ID)
		}
	}
	// Build the same picker as the normal sync. Duplicate IDs are
	// ambiguous even when the cards have different display names.
	ids := make([]string, len(cards))
	counts := map[string]int{}
	for i, card := range cards {
		id := card.ID
		if id == "" {
			id = legacy[card.Name+"\x00"+card.Revision]
		}
		ids[i] = id
		counts[id]++
	}
	c := catalog{live: map[string]identity{}, exact: candidates{}, aliases: candidates{}}
	for i, card := range cards {
		id := ids[i]
		if validKey(id) && counts[id] == 1 {
			c.names = append(c.names, card.Name)
			c.add(identity{ID: id, Name: card.Name}, nil)
		}
	}
	if len(cards) != 0 && len(c.live) == 0 {
		return People{}, ErrConflict
	}
	return c.directory(), nil
}

// SyncPeople resolves only active selections. Reads refresh identities but
// never create files. New file requests are committed with their diary action
// and retried after restart. Serialize scans so an old snapshot cannot undo
// the result of a newer one. The caller bounds lock and Core time together.
func (s *Store) SyncPeople(ctx context.Context, vault PersonVault, photos []PersonLink, create bool) (People, error) {
	var result People
	raw, err := json.Marshal(append([]PersonLink{}, photos...))
	if err != nil {
		return People{}, err
	}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lock, "person-directory"); err != nil {
			return err
		}
		c, err := loadCatalog(ctx, tx, vault)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, peopleCurrent, string(raw))
		if err != nil {
			return err
		}
		selections, err := pgx.CollectRows(rows, pgx.RowToStructByPos[selection])
		if err != nil {
			return err
		}
		var failures bool
		for i, item := range selections {
			id, err := c.bind(ctx, tx, vault, item, create)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				failures = true
				continue
			}
			selections[i].ID = id
		}
		result = c.directory()
		for _, item := range selections {
			p, ok := c.live[item.ID]
			if !ok || !personcard.ValidName(p.Name) || item.Label == p.Name {
				continue
			}
			if item.Gallery {
				if utf8.RuneCountInString(p.Name) <= 48 {
					result.Changes = append(result.Changes, Rename{PersonLink{Key: item.Key, Ordinal: item.Ordinal, Name: item.Label, PersonID: item.SelectedID}, p.Name})
				}
			} else {
				if result.values[item.Key] == nil {
					result.values[item.Key] = map[int]string{}
				}
				result.values[item.Key][item.Ordinal] = p.Name
			}
		}
		result.Pending = failures
		return nil
	})
	return result, err
}
