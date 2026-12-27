package apkg

import (
	"strconv"
	"strings"
)

// Anki ordinals are zero-based, whereas {{c1::...}} is one-based. Every
// occurrence of the active number is hidden, including repeated answers.
// Never copy Anki's data-cloze attribute, which would disclose the solution.
func renderCloze(text string, ord int) (string, string, error) {
	var front, back strings.Builder
	found := false
	for {
		before, rest, more := strings.Cut(text, "{{")
		if strings.Contains(before, "}}") {
			return "", "", errBasic
		}
		front.WriteString(before)
		back.WriteString(before)
		if !more {
			break
		}
		payload, tail, closed := strings.Cut(rest, "}}")
		if !closed || strings.Contains(payload, "{{") || strings.HasPrefix(tail, "}") {
			return "", "", errBasic
		}
		text = tail
		label, body, ok := strings.Cut(payload, "::")
		if !ok || !strings.HasPrefix(label, "c") {
			return "", "", errBasic
		}
		number, err := strconv.Atoi(label[1:])
		if err != nil || number < 1 || number > maxCards || strconv.Itoa(number) != label[1:] {
			return "", "", errBasic
		}
		answer, hint, _ := strings.Cut(body, "::")
		if strings.TrimSpace(answer) == "" || strings.Contains(hint, "::") {
			return "", "", errBasic
		}
		if number == ord+1 {
			found = true
			if hint == "" {
				hint = "..."
			}
			front.WriteString("[" + hint + "]")
			back.WriteString("<b>" + answer + "</b>")
		} else {
			front.WriteString(answer)
			back.WriteString(answer)
		}
	}
	if !found {
		return "", "", errBasic
	}
	return front.String(), back.String(), nil
}
