package apkg

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Anki field references and conditional sections are data, never executable
// code. Compile once per used note type. Do not parse substituted fields again.
type cardFormat struct {
	front, back side
}

type side struct {
	parts []part
	cloze int // field index, -1 for normal cards
}

type part struct {
	op    byte // literal, field, FrontSide, cloze, # or ^
	text  string
	field int
	skip  int // index immediately after a conditional section
}

// Match the formatting elements supported by Notes. Never copy attributes,
// scripts, CSS, external resource references or partial tags from templates.
var simpleTag = regexp.MustCompile(`(?i)^</?(?:p|div|span|b|strong|i|em|u|s|sub|sup|small|mark|h[1-4]|ol|ul|li|blockquote|table|thead|tbody|tr|th|td|code|pre|br|hr)\s*/?>$`)
var separator = regexp.MustCompile(`(?i)^<hr\s+id\s*=\s*(?:answer|"answer"|'answer')\s*/?>$`)

func safeLiteral(s string) (string, bool) {
	var out strings.Builder
	for {
		before, tag, found := strings.Cut(s, "<")
		out.WriteString(before)
		if !found {
			return out.String(), true
		}
		end := strings.IndexByte(tag, '>')
		if end < 0 {
			return "", false
		}
		s, tag = tag[end+1:], "<"+tag[:end+1]
		switch {
		case separator.MatchString(tag):
			out.WriteString("<hr>")
		case simpleTag.MatchString(tag):
			out.WriteString(tag)
		default:
			return "", false
		}
	}
}

// Modern collections may contain unsupported stock note types even when
// none of their notes were exported. Only compile models in actual use.
func (m *model) compile() error {
	if m.Kind > 1 || len(m.Fields) == 0 || len(m.Templates) == 0 || m.Kind == 1 && len(m.Templates) != 1 {
		return errBasic
	}
	if len(m.Fields) > 64 || len(m.Templates) > 32 {
		return errSize
	}
	index := make(map[string]int, len(m.Fields))
	m.source = -1
	for i, f := range m.Fields {
		_, dup := index[f.Name]
		if f.Ord != i || dup || !validName(f.Name, 256) || strings.TrimSpace(f.Name) != f.Name ||
			strings.ContainsAny(f.Name, "{}:") || strings.ContainsAny(f.Name[:1], "#^/!") || f.Name == "FrontSide" {
			return errBasic
		}
		index[f.Name] = i
		if f.Name == "Source" {
			m.source = i
		}
	}
	formats := make([]cardFormat, len(m.Templates))
	for _, t := range m.Templates {
		if t.Ord < 0 || t.Ord >= len(formats) || formats[t.Ord].front.parts != nil {
			return errBasic
		}
		front, err := compileSide(t.Front, index, false)
		if err != nil {
			return err
		}
		back, err := compileSide(t.Back, index, true)
		if err != nil {
			return err
		}
		if front.cloze != back.cloze || (front.cloze >= 0) != (m.Kind == 1) {
			return errBasic
		}
		formats[t.Ord] = cardFormat{front, back}
	}
	if m.basic() {
		formats[0].front.parts = []part{{op: 'f', field: 0}}
		formats[0].back.parts = []part{{op: 'f', field: 1}}
	}
	m.formats = formats
	return nil
}

func compileSide(raw string, fields map[string]int, answer bool) (side, error) {
	out := side{cloze: -1}
	if len(raw) > maxCardBytes {
		return side{}, errSize
	}
	if !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) || hasMedia(raw) {
		return side{}, errBasic
	}
	var stack []int
	var refs uint64
	for raw != "" {
		if len(out.parts) >= 256 {
			return side{}, errSize
		}
		literal, rest, more := strings.Cut(raw, "{{")
		if literal != "" {
			text, ok := safeLiteral(literal)
			if !ok || strings.Contains(literal, "}}") {
				return side{}, errBasic
			}
			out.parts = append(out.parts, part{op: 'l', text: text})
		}
		if !more {
			break
		}
		name, tail, closed := strings.Cut(rest, "}}")
		name = strings.TrimSpace(name)
		if !closed || name == "" {
			return side{}, errBasic
		}
		raw = tail
		if name == "FrontSide" && answer {
			out.parts = append(out.parts, part{op: 'q'})
			continue
		}
		op := byte('f')
		switch {
		case strings.HasPrefix(name, "cloze:"):
			op, name = 'c', strings.TrimSpace(name[len("cloze:"):])
		case strings.ContainsAny(name[:1], "#^/"):
			op, name = name[0], strings.TrimSpace(name[1:])
		}
		idx, ok := fields[name]
		if !ok {
			return side{}, errBasic
		}
		switch op {
		case '#', '^':
			if len(stack) >= 8 {
				return side{}, errSize
			}
			stack = append(stack, len(out.parts))
		case '/':
			if len(stack) == 0 {
				return side{}, errBasic
			}
			start := stack[len(stack)-1]
			if out.parts[start].field != idx {
				return side{}, errBasic
			}
			stack = stack[:len(stack)-1]
			out.parts[start].skip = len(out.parts)
			continue
		case 'c':
			if out.cloze >= 0 {
				return side{}, errBasic
			}
			out.cloze = idx
		case 'f':
			refs |= 1 << idx
		}
		out.parts = append(out.parts, part{op: op, field: idx})
	}
	if len(out.parts) > 256 {
		return side{}, errSize
	}
	if len(stack) != 0 || out.cloze < 0 && refs == 0 || out.cloze >= 0 && refs&(1<<out.cloze) != 0 {
		return side{}, errBasic
	}
	return out, nil
}

func (s side) render(fields []string, front, cloze string) (string, uint64, error) {
	var out strings.Builder
	// A repeated condition must not rescan a large whitespace-only field.
	var nonempty, refs uint64
	for i, value := range fields {
		if strings.TrimSpace(value) != "" {
			nonempty |= 1 << i
		}
	}
	for i := 0; i < len(s.parts); {
		p := s.parts[i]
		i++
		var value string
		switch p.op {
		case '#', '^':
			present := nonempty&(1<<p.field) != 0
			if present != (p.op == '#') {
				i = p.skip
			}
			continue
		case 'q':
			value = front
		case 'l':
			value = p.text
		case 'c', 'f':
			value = fields[p.field]
			if p.op == 'c' {
				value = cloze
			}
			refs |= nonempty & (1 << p.field)
		}
		if len(value) > maxCardBytes-out.Len() {
			return "", 0, errSize
		}
		out.WriteString(value)
	}
	if refs == 0 || s.cloze >= 0 && refs&(1<<s.cloze) == 0 {
		return "", 0, errBasic
	}
	return out.String(), refs, nil
}
