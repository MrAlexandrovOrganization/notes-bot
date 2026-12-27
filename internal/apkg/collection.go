package apkg

import (
	"bytes"
	"context"
	"embed"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/util/ioutil"
	"github.com/ncruces/go-sqlite3/vfs/readervfs"
	"golang.org/x/net/html"
	"golang.org/x/text/unicode/norm"
)

//go:embed sql/*.sql
var queries embed.FS

func parseCollection(data []byte, modern bool) ([]Card, error) {
	// Each import sees one immutable snapshot through a private VFS handle.
	// Neither an archive path nor SQL from a card ever reaches the filesystem.
	name := uuid.NewString()
	readervfs.Create(name, ioutil.NewSizeReaderAt(bytes.NewReader(data)))
	defer readervfs.Delete(name)
	db, err := sqlite3.OpenFlags("file:"+name+"?vfs=reader&immutable=1", sqlite3.OPEN_READONLY|sqlite3.OPEN_URI)
	if err != nil {
		return nil, errArchive
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	db.SetInterrupt(ctx)
	db.HardHeapLimit(8 << 20)
	db.Limit(sqlite3.LIMIT_LENGTH, 1<<20)
	db.Limit(sqlite3.LIMIT_ATTACHED, 0)
	db.Limit(sqlite3.LIMIT_EXPR_DEPTH, 32)
	db.Limit(sqlite3.LIMIT_COLUMN, 128)
	for _, op := range []sqlite3.DBConfig{sqlite3.DBCONFIG_TRUSTED_SCHEMA, sqlite3.DBCONFIG_ENABLE_TRIGGER, sqlite3.DBCONFIG_ENABLE_VIEW} {
		if _, err := db.Config(op, false); err != nil {
			return nil, errArchive
		}
	}
	if err := db.SetAuthorizer(func(action sqlite3.AuthorizerActionCode, _, _, _, _ string) sqlite3.AuthorizerReturnCode {
		if action == sqlite3.AUTH_READ || action == sqlite3.AUTH_SELECT {
			return sqlite3.AUTH_OK
		}
		return sqlite3.AUTH_DENY
	}); err != nil {
		return nil, errArchive
	}
	// Required by Anki's schema. Our queries never compare or sort names.
	if err := db.CreateCollation("unicase", bytes.Compare); err != nil {
		return nil, errArchive
	}
	c := collection{db: db}
	if err := c.metadata(modern); err != nil {
		return nil, err
	}
	return c.readCards()
}

type collection struct {
	db     *sqlite3.Conn
	models map[int64]*model
	decks  map[int64]deck
}

// Only fixed, read-only table scans, without joins, views or virtual tables.
func (c *collection) query(name string, limit int, read func(*sqlite3.Stmt) error) error {
	sql, err := queries.ReadFile("sql/" + name + ".sql")
	if err != nil {
		return errArchive
	}
	s, _, err := c.db.PrepareFlags(string(sql), sqlite3.PREPARE_NO_VTAB)
	if err != nil || s == nil {
		return errArchive
	}
	defer s.Close()
	count := 0
	for s.Step() {
		count++
		if count > limit {
			return errSize
		}
		if err := read(s); err != nil {
			return err
		}
	}
	if s.Err() != nil || count == 0 {
		return errArchive
	}
	return nil
}

type note struct {
	model        *model
	guid         string
	fields, tags []string
	tagBytes     int
	seen         bool
}

func (c *collection) readCards() ([]Card, error) {
	notes := map[int64]*note{}
	guids := map[string]bool{}
	total := 0
	err := c.query("notes", maxCards, func(s *sqlite3.Stmt) error {
		if s.ColumnType(0) != sqlite3.INTEGER || s.ColumnType(1) != sqlite3.TEXT || s.ColumnType(2) != sqlite3.INTEGER ||
			s.ColumnType(3) != sqlite3.TEXT || s.ColumnType(4) != sqlite3.TEXT {
			return errArchive
		}
		id, guid, mid := s.ColumnInt64(0), s.ColumnText(1), s.ColumnInt64(2)
		// Swift compares canonically equivalent strings as equal. Reject
		// noncanonical IDs instead of changing them or aliasing reviews.
		if !validName(guid, 128) || strings.ContainsFunc(guid, unicode.IsSpace) || !norm.NFC.IsNormalString(guid) || id == 0 {
			return errArchive
		}
		if guids[guid] || notes[id] != nil {
			return errDuplicate
		}
		guids[guid] = true
		m := c.models[mid]
		if m == nil {
			return errBasic
		}
		if m.formats == nil {
			if err := m.compile(); err != nil {
				return err
			}
		}
		tags, fields := s.ColumnText(3), s.ColumnText(4)
		size := len(guid) + len(tags) + len(fields)
		total += size
		if size > maxCardBytes || total > maxContent || len(tags) > 4096 {
			return errSize
		}
		if !utf8.ValidString(fields) || !utf8.ValidString(tags) || strings.ContainsRune(fields, 0) || strings.ContainsRune(tags, 0) {
			return errArchive
		}
		parts := strings.SplitN(fields, "\x1f", len(m.Fields)+1)
		if len(parts) != len(m.Fields) {
			return errBasic
		}
		for _, part := range parts {
			if hasMedia(part) {
				return errMedia
			}
		}
		tagList := strings.Fields(tags)
		if len(tagList) > 128 {
			return errSize
		}
		notes[id] = &note{model: m, guid: guid, fields: parts, tags: tagList, tagBytes: len(tags)}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// A note may supply multiple cards. Bound the rendered output separately
	// from the source so repeated fields and sibling cards count in full.
	total = 0
	seen := map[string]bool{}
	cards := make([]Card, 0, len(notes))
	err = c.query("cards", maxCards, func(s *sqlite3.Stmt) error {
		if s.ColumnType(0) != sqlite3.INTEGER || s.ColumnType(1) != sqlite3.INTEGER || s.ColumnType(2) != sqlite3.INTEGER {
			return errArchive
		}
		n := notes[s.ColumnInt64(0)]
		if n == nil {
			return errArchive
		}
		ord := s.ColumnInt64(2)
		if ord < 0 || ord >= maxCards {
			return errBasic
		}
		d := c.decks[s.ColumnInt64(1)]
		if !validName(d.Name, 512) {
			return errArchive
		}
		for _, component := range strings.Split(d.Name, "::") {
			if strings.TrimSpace(component) == "" {
				return errArchive
			}
		}
		card, err := n.render(int(ord))
		if err != nil {
			return err
		}
		if seen[card.ID] {
			return errDuplicate
		}
		seen[card.ID] = true
		n.seen = true
		card.Deck = d.Name
		size := len(card.ID) + len(card.Front) + len(card.Back) + len(card.Source) + n.tagBytes
		total += size + len(card.Deck)
		if size > maxCardBytes || total > maxContent {
			return errSize
		}
		cards = append(cards, card)
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, n := range notes {
		if !n.seen {
			return nil, errArchive
		}
	}
	return cards, nil
}

func (n *note) render(ord int) (Card, error) {
	// Spaces are forbidden in source GUIDs. The sibling ID namespace can
	// therefore never collide with an existing card or its Notes reviews.
	card := Card{ID: n.guid, Tags: n.tags}
	if ord != 0 {
		card.ID = "anki " + strconv.Itoa(ord) + " " + n.guid
	}
	m := n.model
	if m.source >= 0 {
		card.Source = n.fields[m.source]
	}
	templateOrd := ord
	var question, answer string
	if m.Kind == 1 {
		templateOrd = 0
		var err error
		question, answer, err = renderCloze(n.fields[m.formats[0].front.cloze], ord)
		if err != nil {
			return Card{}, err
		}
	}
	if templateOrd >= len(m.formats) {
		return Card{}, errBasic
	}
	t := m.formats[templateOrd]
	front, qrefs, err := t.front.render(n.fields, "", question)
	if err != nil {
		return Card{}, err
	}
	back, arefs, err := t.back.render(n.fields, front, answer)
	if err != nil {
		return Card{}, err
	}
	// A plain card whose answer merely repeats the question has no answer.
	if m.Kind == 0 && arefs&^qrefs == 0 {
		return Card{}, errBasic
	}
	if hasMedia(front) || hasMedia(back) {
		return Card{}, errMedia
	}
	card.Front, card.Back = front, back
	return card, nil
}

func validName(s string, limit int) bool {
	return len(s) <= limit && strings.TrimSpace(s) != "" && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) == -1
}

// Detect missing media even if the deck was exported without the attachments.
// This is not a sanitizer. Rendering clients must use their own allowlist.
func hasMedia(s string) bool {
	if strings.Contains(strings.ToLower(s), "[sound:") || (strings.Contains(s, "![") && strings.Contains(s, "](")) {
		return true
	}
	if !strings.Contains(s, "<") {
		return false
	}
	tokens := html.NewTokenizer(strings.NewReader(s))
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			return false
		case html.StartTagToken, html.SelfClosingTagToken:
			tag, _ := tokens.TagName()
			switch string(tag) {
			case "img", "audio", "video", "object", "iframe", "embed", "svg", "source", "script", "picture":
				return true
			}
		}
	}
}
