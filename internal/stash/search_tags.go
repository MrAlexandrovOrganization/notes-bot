package stash

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Quoted #tags use JSON string escaping. A quoted label is one filter, never
// a free-text query or a list of comma-separated tags.
func splitSearch(query string) (text, include, exclude []string, err error) {
	for {
		query = strings.TrimLeftFunc(query, unicode.IsSpace)
		if query == "" {
			return text, include, exclude, nil
		}
		var tags *[]string
		if strings.HasPrefix(query, "-#") {
			tags = &exclude
			query = query[2:]
		} else if strings.HasPrefix(query, "#") {
			tags = &include
			query = query[1:]
		}
		if tags != nil && strings.HasPrefix(query, `"`) {
			var label string
			decoder := json.NewDecoder(strings.NewReader(query))
			if decoder.Decode(&label) != nil || strings.TrimSpace(label) == "" || strings.ContainsAny(label, ",\uFFFD") || strings.ContainsFunc(label, unicode.IsControl) {
				return nil, nil, nil, ErrInvalid
			}
			query = query[decoder.InputOffset():]
			if next, _ := utf8.DecodeRuneInString(query); query != "" && !unicode.IsSpace(next) {
				return nil, nil, nil, ErrInvalid
			}
			*tags = append(*tags, label)
			continue
		}
		n := strings.IndexFunc(query, unicode.IsSpace)
		if n < 0 {
			n = len(query)
		}
		word := query[:n]
		query = query[n:]
		if tags == nil {
			text = append(text, word)
		} else if word != "" {
			*tags = append(*tags, word)
		}
	}
}
