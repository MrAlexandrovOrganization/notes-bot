package apkg

import (
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// x/net/html silently discards duplicate names. Require one source in
// the raw tag as well as a matching attribute after HTML tokenization.
var imageSource = regexp.MustCompile(`(?i)\ssrc\s*=`)

// Templates never resolve files. Only fields can reference packaged media.
func hasMedia(s string) bool {
	_, _, err := prepareField(s, "", nil)
	return err != nil
}

// Preserve field bytes except for supported media references. The placeholders
// are readable on older clients. New clients render the bytes natively below
// the corresponding field, never in the browser or a shared media directory.
func prepareField(s, side string, media map[string]Attachment) (string, []Attachment, error) {
	if strings.Contains(s, "![") && strings.Contains(s, "](") {
		return "", nil, errMedia
	}
	if !strings.Contains(s, "<") && !strings.Contains(s, "[") {
		return s, nil, nil
	}
	var out strings.Builder
	var items []Attachment
	attach := func(name, alt string, audio bool) error {
		item, ok := media[name]
		if !ok || !validMediaName(name) || audio != (item.MIME == "audio/wav") || len(items) >= 8 ||
			len(alt) > 512 || !utf8.ValidString(alt) || strings.IndexFunc(alt, unicode.IsControl) != -1 {
			return errMedia
		}
		item.Side, item.Alt = side, alt
		items = append(items, item)
		if audio {
			out.WriteString("[Аудио]")
		} else {
			out.WriteString("[Изображение]")
		}
		return nil
	}
	tokens := html.NewTokenizer(strings.NewReader(s))
	for {
		kind := tokens.Next()
		raw := string(tokens.Raw())
		switch kind {
		case html.ErrorToken:
			if tokens.Err() != io.EOF || raw != "" {
				return "", nil, errMedia
			}
			if len(items) == 0 {
				return s, nil, nil
			}
			return out.String(), items, nil
		case html.StartTagToken, html.SelfClosingTagToken:
			tag, more := tokens.TagName()
			switch string(tag) {
			case "img":
				var name, alt string
				if len(imageSource.FindAllStringIndex(raw, 2)) != 1 {
					return "", nil, errMedia
				}
				for more {
					key, value, hasNext := tokens.TagAttr()
					more = hasNext
					switch string(key) {
					case "src":
						name = string(value)
					case "alt":
						alt = string(value)
					case "width", "height", "title": // Discard presentation attributes.
					default:
						return "", nil, errMedia
					}
				}
				if err := attach(name, alt, false); err != nil {
					return "", nil, err
				}
				continue
			case "audio", "video", "object", "iframe", "embed", "svg", "source", "script", "picture":
				return "", nil, errMedia
			}
		case html.TextToken:
			for {
				text, tail, ok := strings.Cut(raw, "[sound:")
				if !ok {
					break
				}
				name, rest, closed := strings.Cut(tail, "]")
				if !closed {
					return "", nil, errMedia
				}
				out.WriteString(text)
				if err := attach(name, "", true); err != nil {
					return "", nil, err
				}
				raw = rest
			}
		}
		if strings.Contains(strings.ToLower(raw), "[sound:") {
			return "", nil, errMedia
		}
		out.WriteString(raw)
	}
}
