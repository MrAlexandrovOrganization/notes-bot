// Package diarytext selects untagged paragraphs in the editable diary section.
package diarytext

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

type Paragraph struct {
	Text       string
	Start, End int
}

func Digest(text string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }

var excluded = regexp.MustCompile("(?im)(^([[:blank:]]*([-+*>]|[0-9]+[.)] |---)|[[:blank:]]{4})|[#@`<>]|~~~|://|www[.]|\\[\\[|!\\[|\\]\\(|::|[[:digit:]]{7})")
var paragraphGap = regexp.MustCompile(`\n[ \t]*\n+`)

// Prefer untagged prose, skip ambiguous duplicates, technical blocks and links.
func Paragraphs(text string) []Paragraph {
	var out []Paragraph
	start := 0
	inFence := ""
	gaps := paragraphGap.FindAllStringIndex(text, -1)
	for _, gap := range append(gaps, []int{len(text), len(text)}) {
		block := text[start:gap[0]]
		offset := start
		start = gap[1]
		fenced := inFence != ""
		for line := range strings.SplitSeq(block, "\n") {
			line = strings.TrimSpace(line)
			if inFence != "" {
				if strings.HasPrefix(line, inFence) {
					inFence = ""
				}
			} else if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
				inFence = line[:3]
				fenced = true
			}
		}
		p := strings.TrimSpace(block)
		length := utf8.RuneCountInString(p)
		if fenced || length < 35 || length > 800 || excluded.MatchString(block) || strings.Count(text, p) != 1 {
			continue
		}
		pos := offset + strings.Index(block, p)
		out = append(out, Paragraph{Text: p, Start: pos, End: pos + len(p)})
	}
	return out
}
