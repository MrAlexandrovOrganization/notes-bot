package commanddraft

import (
	"regexp"
	"strings"
	"unicode"
)

// Candidate is a snapshot from Core. Key is only valid inside one preview.
type Candidate struct {
	Key      string `json:"key"`
	Title    string `json:"title"`
	Index    int    `json:"index"`
	ID       string `json:"task_id"`
	Revision string `json:"revision"`
}

var amount = regexp.MustCompile(`^[0-9]+(к|k|тыс|руб|р|млн)$`)

func tokens(text string) map[string]bool {
	words := strings.FieldsFunc(strings.ReplaceAll(strings.ToLower(strings.ReplaceAll(text, "₽", " руб ")), "ё", "е"), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	set := make(map[string]bool, len(words))
	for _, word := range words {
		switch word {
		case "в", "на", "из", "и", "с", "к", "для", "про", "по", "о", "об", "за":
			continue
		case "деньги", "деньгами", "деньгах", "рублей", "рубля", "руб", "рубль":
			word = "денег"
		}
		set[word] = true
		// Amounts in task titles are often abbreviated (e.g. 10к or 500₽).
		if amount.MatchString(word) {
			set["денег"] = true
		}
	}
	return set
}

// Match permits extra context in the task but keeps every explicit qualifier.
func Match(query, title string) bool {
	if query == "" {
		return true
	}
	q, t := tokens(query), tokens(title)
	for word := range q {
		if !t[word] {
			return false
		}
	}
	return len(q) > 0
}
