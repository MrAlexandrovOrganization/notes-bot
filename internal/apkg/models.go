package apkg

import (
	"encoding/json"
	"strings"

	"github.com/ncruces/go-sqlite3"
	"google.golang.org/protobuf/encoding/protowire"
)

type deck struct {
	Name string `json:"name"`
}

type model struct {
	Kind      uint64     `json:"type"`
	Fields    []field    `json:"flds"`
	Templates []template `json:"tmpls"`

	formats []cardFormat
	source  int
}

type field struct {
	Name string `json:"name"`
	Ord  int    `json:"ord"`
}

type template struct {
	Ord   int    `json:"ord"`
	Front string `json:"qfmt"`
	Back  string `json:"afmt"`
}

// Keep the original importer’s field-only output for existing Basic decks
// after validating both sides, including any otherwise ignored markup.
func (m model) basic() bool {
	if m.Kind != 0 || len(m.Templates) != 1 || (len(m.Fields) != 2 && len(m.Fields) != 3) {
		return false
	}
	for i, f := range m.Fields {
		if f.Ord != i || f.Name != [3]string{"Front", "Back", "Source"}[i] {
			return false
		}
	}
	t := m.Templates[0]
	return strings.Contains(t.Front, "{{Front}}") &&
		!strings.Contains(t.Front, "{{Back}}") &&
		strings.Contains(t.Back, "{{Back}}")
}

// Anki 25.09.2 rslib/src/import_export/package/meta.rs maps legacy packages
// to schema 11 (JSON) and modern packages to schema 18 (tables + protobuf).
func (c *collection) metadata(modern bool) error {
	if !modern {
		return c.query("legacy", 1, func(s *sqlite3.Stmt) error {
			if json.Unmarshal(s.ColumnRawText(0), &c.decks) != nil || json.Unmarshal(s.ColumnRawText(1), &c.models) != nil {
				return errArchive
			}
			return nil
		})
	}
	if err := c.query("version", 1, func(s *sqlite3.Stmt) error {
		if s.ColumnInt64(0) != 18 {
			return errVersion
		}
		return nil
	}); err != nil {
		return err
	}
	c.decks = map[int64]deck{}
	c.models = map[int64]*model{}
	if err := c.query("decks", maxCards+1, func(s *sqlite3.Stmt) error {
		name := s.ColumnText(1)
		if len(name) > 512 {
			return errArchive
		}
		c.decks[s.ColumnInt64(0)] = deck{strings.ReplaceAll(name, "\x1f", "::")}
		return nil
	}); err != nil {
		return err
	}
	if err := c.query("models", 256, func(s *sqlite3.Stmt) error {
		m := &model{}
		if !decodeConfig(s.ColumnRawBlob(1), m, nil) {
			return errArchive
		}
		c.models[s.ColumnInt64(0)] = m
		return nil
	}); err != nil {
		return err
	}
	// Anki also exports fields and templates of unused stock note types.
	if err := c.query("fields", 2048, func(s *sqlite3.Stmt) error {
		if m := c.models[s.ColumnInt64(0)]; m != nil {
			if len(s.ColumnRawText(2)) > 256 {
				return errSize
			}
			m.Fields = append(m.Fields, field{Name: s.ColumnText(2), Ord: s.ColumnInt(1)})
		}
		return nil
	}); err != nil {
		return err
	}
	return c.query("templates", 1024, func(s *sqlite3.Stmt) error {
		if m := c.models[s.ColumnInt64(0)]; m != nil {
			if len(s.ColumnRawBlob(2)) > maxCardBytes {
				return errSize
			}
			var t template
			if !decodeConfig(s.ColumnRawBlob(2), nil, &t) {
				return errArchive
			}
			if s.ColumnType(1) != sqlite3.INTEGER {
				return errArchive
			}
			t.Ord = s.ColumnInt(1)
			m.Templates = append(m.Templates, t)
		}
		return nil
	})
}

// Read only Notetype.Config.kind and Template.Config.{q_format,a_format}
// from Anki's proto/anki/notetypes.proto. Skip unknown protobuf fields.
func decodeConfig(data []byte, m *model, t *template) bool {
	for len(data) > 0 {
		num, typ, n := protowire.ConsumeTag(data)
		if n < 0 {
			return false
		}
		data = data[n:]
		switch {
		case m != nil && num == 1 && typ == protowire.VarintType:
			m.Kind, n = protowire.ConsumeVarint(data)
		case t != nil && num == 1 && typ == protowire.BytesType:
			t.Front, n = protowire.ConsumeString(data)
		case t != nil && num == 2 && typ == protowire.BytesType:
			t.Back, n = protowire.ConsumeString(data)
		default:
			n = protowire.ConsumeFieldValue(num, typ, data)
		}
		if n < 0 {
			return false
		}
		data = data[n:]
	}
	return true
}
