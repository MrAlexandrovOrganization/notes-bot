package commanddraft

import (
	"strings"
	"time"
)

// parseCompletion keeps ambiguous completion commands out of the generative
// fallback. Only explicit commands can produce a search query for a single task.
func parseCompletion(unknown Draft, now time.Time) (Draft, bool) {
	words := strings.Fields(unknown.Title)
	const punctuation = " ,:;–—.!?«»\""
	lower := func(word string) string { return strings.ToLower(strings.Trim(word, punctuation)) }
	creation := reminderPrefix.MatchString(unknown.Title) || taskPrefix.MatchString(unknown.Title)
	operation := -1
	mark := false
	unsafe := strings.ContainsAny(unknown.Title, ";?")
	for i, word := range words {
		switch lower(word) {
		case "закрыть", "завершить", "отметить":
			if creation && i > 0 {
				continue
			}
		case "закрой", "закройте", "заверши", "завершите", "отметь", "отметьте":
		case "закрывай", "завершай", "отмечай", "закрывайте", "завершайте", "отмечайте":
			unsafe = true
		case "не", "нет", "нельзя", "никогда", "невыполненной", "невыполненным", "невыполненную", "отмени", "создай", "добавь", "напомни", "поставь", "удали", "перенеси", "или", "затем", "потом", "послезавтра", "задачи", "все", "всё":
			unsafe = true
			continue
		default:
			continue
		}
		if operation >= 0 {
			unsafe = true
		}
		operation = i
		mark = strings.HasPrefix(lower(word), "отмет")
	}
	if operation < 0 {
		return Draft{}, false
	}
	unknown.Recognizer = "rules-v2"
	if unsafe {
		return unknown, true
	}

	var title []string
	var task, status, day, typo bool
	date := now
	for i, word := range words {
		if i == operation {
			continue
		}
		token := lower(word)
		switch token {
		case "пожалуйста", "":
			continue
		case "задачу", "задача":
			if task {
				return unknown, true
			}
			task = true
		case "сегодня", "вчера", "завтра", "вчерашнюю", "сегодняшнюю", "завтрашнюю":
			if day {
				return unknown, true
			}
			day = true
			if len(title) > 0 {
				switch lower(title[len(title)-1]) {
				case "на", "за", "из":
					title = title[:len(title)-1]
				}
			}
			if strings.HasPrefix(token, "вчера") {
				date = now.AddDate(0, 0, -1)
			}
			if strings.HasPrefix(token, "завтра") {
				date = now.AddDate(0, 0, 1)
			}
		case "выполненной", "выполненную", "выполненным", "выполненой", "выполнено", "сделанной", "завершённой", "завершенной", "выделенной":
			if status || (token == "выделенной" && !mark) {
				return unknown, true
			}
			status = true
			typo = token == "выделенной"
			if len(title) > 0 && lower(title[len(title)-1]) == "как" {
				title = title[:len(title)-1]
			}
		case "про":
			if len(title) > 0 {
				title = append(title, word)
			}
		default:
			if i < operation {
				return unknown, true
			}
			title = append(title, word)
		}
	}
	if (mark && !status) || (!task && (!mark || typo || len(title) == 0)) {
		return unknown, true
	}
	query := strings.Trim(strings.Join(title, " "), punctuation)
	if query == "" && len(title) > 0 {
		return unknown, true
	}
	return Draft{Recognizer: "rules-v2", Kind: "complete_task", Title: query, Date: date.Format(time.DateOnly)}, true
}
