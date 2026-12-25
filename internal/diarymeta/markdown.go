// Package diarymeta stores a projection of Notes decisions in a daily note.
// Only the eight reserved top-level properties belong to this codec.
package diarymeta

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"

	"notes-bot/internal/personcard"
)

type Day struct{ People, Places Field }

// An absent field has no action key. A removal keeps its key as a tombstone.
// Each selected value has a corresponding ID, empty if there is no binding.
type Field struct {
	Key, State  string
	Values, IDs []string
}

var errInvalid = errors.New("unsafe diary metadata")

const (
	people = "notes_people"
	places = "notes_places"
	link   = "[[Tags/People/"
)

func validID(s string) bool {
	id, err := uuid.Parse(s)
	return err == nil && id != uuid.Nil && id.String() == s
}

func (f Field) valid() bool {
	switch f.State {
	case "":
		return f.Key == "" && len(f.Values) == 0 && len(f.IDs) == 0
	case "none", "unknown", "later", "removed":
		return validID(f.Key) && len(f.Values) == 0 && len(f.IDs) == 0
	case "selected":
		if !validID(f.Key) || len(f.Values) == 0 || len(f.Values) > 50 || len(f.Values) != len(f.IDs) {
			return false
		}
		for i, s := range f.Values {
			if s == "" || !utf8.ValidString(s) || strings.TrimSpace(s) != s || utf8.RuneCountInString(s) > 120 ||
				strings.IndexFunc(s, unicode.IsControl) >= 0 || strings.ContainsAny(s, "\ufffe\uffff") ||
				f.IDs[i] != "" && !validID(f.IDs[i]) {
				return false
			}
			for _, prev := range f.Values[:i] {
				if strings.EqualFold(s, prev) {
					return false
				}
			}
		}
		return true
	}
	return false
}

// Core also splits the diary on literal "---" inside scalars. Escape those
// hyphens without changing what either a YAML or JSON reader sees.
func list(values []string) string {
	if len(values) == 0 {
		return "[]"
	}
	raw, _ := json.Marshal(values)
	return strings.ReplaceAll(string(raw), "---", `\u002d\u002d\u002d`)
}

func (f Field) encode(name string, out map[string]string) error {
	if !f.valid() {
		return errInvalid
	}
	if f.State == "" {
		return nil
	}
	values := append([]string(nil), f.Values...)
	if name == people {
		for i, s := range values {
			if f.IDs[i] != "" && personcard.ValidName(s) {
				values[i] = link + s + "]]"
			} else if strings.HasPrefix(s, link) && strings.HasSuffix(s, "]]") {
				return errInvalid
			}
		}
	}
	out[name] = list(values)
	out[name+"_ids"] = list(f.IDs)
	out[name+"_key"] = f.Key
	out[name+"_state"] = f.State
	return nil
}

func decode(name string, props map[string]string) (Field, error) {
	f := Field{Key: props[name+"_key"], State: props[name+"_state"]}
	if f.State == "selected" {
		if json.Unmarshal([]byte(props[name]), &f.Values) != nil || json.Unmarshal([]byte(props[name+"_ids"]), &f.IDs) != nil {
			return Field{}, errInvalid
		}
		if name == people {
			for i, s := range f.Values {
				if strings.HasPrefix(s, link) && strings.HasSuffix(s, "]]") {
					f.Values[i] = s[len(link) : len(s)-2]
				}
			}
		}
	}
	return f, nil
}

var keys = []string{people, people + "_ids", people + "_state", people + "_key", places, places + "_ids", places + "_state", places + "_key"}

func (d Day) properties() (map[string]string, error) {
	m := make(map[string]string)
	if err := d.People.encode(people, m); err != nil {
		return nil, err
	}
	return m, d.Places.encode(places, m)
}

type document struct {
	day           Day
	lines         []string
	owned         map[int]string
	props         map[string]string
	newline, tail string
}

// A property editor can turn an inline JSON array into a YAML block list.
// Own only the key line and each individual item line. Never consume a blank
// line, a standalone comment or the start of the next property.
func (doc *document) property(k, v *yaml.Node, end int) error {
	index := k.Line - 1
	if index < 0 || index >= len(doc.lines) || end <= index || end > len(doc.lines) ||
		!strings.HasPrefix(doc.lines[index], k.Value+":") || k.LineComment != "" || v.LineComment != "" || v.Anchor != "" {
		return errInvalid
	}
	doc.owned[index] = k.Value
	var raw string
	switch {
	case strings.HasSuffix(k.Value, "_state") || strings.HasSuffix(k.Value, "_key"):
		if v.Kind != yaml.ScalarNode || v.Tag != "!!str" || v.Line != k.Line {
			return errInvalid
		}
		raw = v.Value
	default:
		if v.Kind != yaml.SequenceNode || v.Tag != "!!seq" || len(v.Content) > 50 {
			return errInvalid
		}
		values := make([]string, 0, len(v.Content))
		for _, item := range v.Content {
			if item.Kind != yaml.ScalarNode || item.Tag != "!!str" || item.Anchor != "" || item.LineComment != "" {
				return errInvalid
			}
			if v.Style&yaml.FlowStyle == 0 {
				i := item.Line - 1
				if i <= index || i >= end || !strings.HasPrefix(strings.TrimSpace(doc.lines[i]), "- ") {
					return errInvalid
				}
				doc.owned[i] = k.Value
			}
			values = append(values, item.Value)
		}
		raw = list(values)
	}
	for i := index + 1; i < end; i++ {
		line := strings.TrimSpace(doc.lines[i])
		if doc.owned[i] == "" && line != "" && !strings.HasPrefix(line, "#") {
			return errInvalid
		}
	}
	doc.props[k.Value] = raw
	return nil
}

func parse(content string) (document, error) {
	var doc document
	first, rest, ok := strings.Cut(content, "\n")
	if !ok || (first != "---" && first != "---\r") || !utf8.ValidString(content) {
		return doc, errInvalid
	}
	doc.newline = "\n"
	if first == "---\r" {
		doc.newline = "\r\n"
	}
	head, end, ok := strings.Cut(rest, "---")
	if !ok || head != "" && !strings.HasSuffix(head, "\n") || end != "" && !strings.HasPrefix(end, "\n") && !strings.HasPrefix(end, "\r\n") {
		return doc, errInvalid
	}
	doc.tail = rest[len(head):]
	doc.owned = make(map[int]string)
	doc.props = make(map[string]string)
	for line := range strings.SplitAfterSeq(head, "\n") {
		if line == "" {
			continue
		}
		plain := strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		// Reject alternate line breaks. YAML line numbers must match byte slices.
		if strings.ContainsAny(plain, "\r\u0085\u2028\u2029") || strings.HasPrefix(plain, "...") {
			return doc, errInvalid
		}
		doc.lines = append(doc.lines, line)
	}
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(head), &root); err != nil {
		return doc, errInvalid
	}
	if len(root.Content) == 0 {
		return doc, nil
	}
	m := root.Content[0]
	if m.Kind != yaml.MappingNode || m.Style != 0 {
		return doc, errInvalid
	}
	// Decode once for duplicate keys, including those in user mappings.
	var checked map[string]any
	if err := m.Decode(&checked); err != nil {
		return doc, errInvalid
	}

	for i := 0; i < len(m.Content); i += 2 {
		k := m.Content[i]
		if k.Kind != yaml.ScalarNode || k.Tag != "!!str" || k.Column != 1 {
			return doc, errInvalid
		}
		if slices.Contains(keys, k.Value) {
			end := len(doc.lines)
			if i+2 < len(m.Content) {
				end = m.Content[i+2].Line - 1
			}
			if err := doc.property(k, m.Content[i+1], end); err != nil {
				return doc, err
			}
		}
	}
	var err error
	if doc.day.People, err = decode(people, doc.props); err != nil {
		return doc, err
	}
	if doc.day.Places, err = decode(places, doc.props); err != nil {
		return doc, err
	}
	// A partial group, a comment on a managed property, or an unexpected
	// representation may be a manual edit. Never silently discard it.
	expected, err := doc.day.properties()
	if err != nil || !maps.Equal(expected, doc.props) {
		return doc, errInvalid
	}
	return doc, nil
}

func Read(content string) (Day, error) {
	doc, err := parse(content)
	if err != nil {
		return Day{}, err
	}
	return doc.day, nil
}

// Write replaces only owned lines, leaving every other byte in place.
// Callers must also check the source revision before replacing the file.
func Write(content string, day Day) (string, error) {
	doc, err := parse(content)
	if err != nil {
		return "", err
	}
	props, err := day.properties()
	if err != nil {
		return "", err
	}
	var out strings.Builder
	out.WriteString("---" + doc.newline)
	for i, line := range doc.lines {
		name, managed := doc.owned[i]
		if !managed || doc.props[name] == props[name] {
			out.WriteString(line)
		} else if value := props[name]; value != "" {
			out.WriteString(name + ": " + value + line[len(strings.TrimRight(line, "\r\n")):])
			props[name] = ""
		}
	}
	for _, name := range keys {
		if value := props[name]; value != "" && doc.props[name] == "" {
			out.WriteString(name + ": " + value + doc.newline)
		}
	}
	out.WriteString(doc.tail)
	return out.String(), nil
}
