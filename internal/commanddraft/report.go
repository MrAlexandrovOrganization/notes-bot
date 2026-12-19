package commanddraft

import (
	"regexp"
	"strings"
	"time"
)

// A report is a hypothesis until it matches an open task. Keep the verb in
// the query so that e.g. buying and returning the same item stay distinct.
var pastVerb = regexp.MustCompile(`^([а-яё]+[аеиоуяы])ла?$`)

func reportVerb(word string) string {
	switch word {
	case "перевёл", "перевел", "перевела":
		return "перевести"
	case "принёс", "принес", "принесла":
		return "принести"
	case "отнёс", "отнес", "отнесла":
		return "отнести"
	case "нашёл", "нашел", "нашла":
		return "найти"
	case "хотел", "хотела", "забыл", "забыла", "планировал", "планировала", "решил", "решила", "думал", "думала", "могла", "был", "была", "собирался", "собиралась":
		return ""
	}
	if m := pastVerb.FindStringSubmatch(word); m != nil {
		return m[1] + "ть"
	}
	return ""
}

func parseReport(unknown Draft, now time.Time) Draft {
	text := strings.ToLower(strings.TrimRight(unknown.Title, ".!"))
	if strings.ContainsAny(text, "?!.,;:") {
		return unknown
	}
	var words []string
	var day, subject bool
	for _, w := range strings.Fields(text) {
		switch w {
		case "сегодня", "вчера":
			if day {
				return unknown
			}
			day = true
			if w == "вчера" {
				now = now.AddDate(0, 0, -1)
			}
		case "я":
			if subject || len(words) > 0 {
				return unknown
			}
			subject = true
		case "уже", "наконец", "наконец-то":
		case "не", "бы", "если", "ли", "или", "и", "но", "а", "завтра", "послезавтра", "почти", "якобы", "вроде", "кажется", "чуть", "потом", "чтобы":
			return unknown
		default:
			words = append(words, w)
		}
	}
	if len(words) < 2 {
		return unknown
	}
	index := 0
	verb := reportVerb(words[index])
	// First person also allows the object before the verb ("я маме позвонил").
	if subject && verb == "" {
		for i := 1; i < len(words); i++ {
			if v := reportVerb(words[i]); v != "" {
				index, verb = i, v
				break
			}
		}
	}
	if verb == "" {
		return unknown
	}
	words[index] = words[0]
	words[0] = verb
	if len(tokens(strings.Join(words[1:], " "))) == 0 {
		return unknown
	}
	return Draft{Kind: "complete_task", Recognizer: "report-v1", Title: strings.Join(words, " "), Date: now.Format(time.DateOnly)}
}
