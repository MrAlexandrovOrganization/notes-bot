package diaryreview

import (
	"encoding/json"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

func validDailyAnswer(value string) bool {
	var names []string
	if !utf8.ValidString(value) || json.Unmarshal([]byte(value), &names) != nil || len(names) == 0 || len(names) > 50 {
		return false
	}
	for i, name := range names {
		if name == "" || strings.TrimSpace(name) != name || utf8.RuneCountInString(name) > 120 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return false
		}
		for _, other := range names[:i] {
			if strings.EqualFold(name, other) {
				return false
			}
		}
	}
	return validSurrogates(value)
}

// encoding/json silently replaces unpaired UTF-16 escapes. PostgreSQL jsonb
// rejects them, so reject those requests before attempting an insert.
func validSurrogates(value string) bool {
	var high bool
	for i := 0; i < len(value); i++ {
		if value[i] != '\\' || value[i+1] != 'u' {
			if high {
				return false
			}
			if value[i] == '\\' {
				i++ // Skip an escaped backslash or quote.
			}
			continue
		}
		// JSON syntax, including the four hex digits, was checked above.
		code, _ := strconv.ParseUint(value[i+2:i+6], 16, 16)
		if high != (code >= 0xDC00 && code <= 0xDFFF) {
			return false
		}
		high = code >= 0xD800 && code <= 0xDBFF
		i += 5
	}
	return !high
}
