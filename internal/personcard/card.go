// Package personcard defines the metadata shared by Notes Core and review.
package personcard

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Card is an immutable snapshot. Older cards have no ID and a blank or
// template-only card has no usable revision for matching a rename.
type Card struct {
	Name, ID, Revision string
	Aliases            []string
}

// ValidName accepts one visible, linkable Obsidian filename stem, allowing
// space for the suffix and the sidecar used by the regular note editor.
func ValidName(name string) bool {
	return name != "" && utf8.ValidString(name) && len(name) <= 230 && utf8.RuneCountInString(name) <= 120 &&
		name == strings.TrimSpace(name) && !strings.HasPrefix(name, ".") && !strings.HasSuffix(name, ".") &&
		!strings.HasSuffix(strings.ToLower(name), ".md") &&
		!strings.ContainsAny(name, `/\:*?"<>|#^[]`) && !strings.Contains(name, "%%") &&
		strings.IndexFunc(name, unicode.IsControl) < 0 && strings.IndexFunc(name, unicode.IsLetter) >= 0
}
