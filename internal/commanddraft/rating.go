package commanddraft

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// A score requires a day or rating context. Consume the entire utterance so
// negations, competing values and unrelated objects cannot become edits.
var ratingContext = regexp.MustCompile(`(^|[ ,])(оцен[а-я]+|переоцени|балл[а-я]*|из (10|десяти)|[0-9]+/10)([ ,.!?]|$)`)
var denominator = regexp.MustCompile(`( из (10|десяти)| ?/ ?10)( баллов)?$`)
var scoreWords = map[string]int{
	"ноль": 0, "нуль": 0, "нулю": 0, "один": 1, "единицу": 1, "два": 2, "двойку": 2, "три": 3, "тройку": 3,
	"четыре": 4, "четверку": 4, "пять": 5, "пятерку": 5, "шесть": 6, "шестерку": 6, "семь": 7, "семерку": 7,
	"восемь": 8, "восьмерку": 8, "девять": 9, "девятку": 9, "десять": 10, "десятку": 10,
}

func parseRating(unknown Draft, now time.Time) (Draft, bool) {
	text := strings.ReplaceAll(strings.ToLower(unknown.Title), "ё", "е")
	if taskPrefix.MatchString(text) || reminderPrefix.MatchString(text) || !ratingContext.MatchString(text) {
		return Draft{}, false
	}
	unknown.Recognizer = "rating-v1"
	text = strings.TrimRight(text, ".!")
	text = denominator.ReplaceAllString(text, "")
	words := strings.Fields(strings.ReplaceAll(text, ",", " "))
	var day, operation string
	var score *int
	var rating, diary bool
	for _, word := range words {
		switch word {
		case "пожалуйста", "мне", "за", "на", "в", "по", "этому", "этот", "для", "у", "меня", "были", "было", "был", "была", "я", "ставлю", "балл", "балла", "баллов":

		case "сегодня", "сегодняшнему", "сегодняшний", "сегодняшнюю", "сегодняшнего", "вчера", "вчерашнему", "вчерашний", "вчерашнюю", "вчерашнего", "позавчера":
			if day != "" {
				return unknown, true
			}
			day = word
			if strings.HasPrefix(word, "вчера") {
				now = now.AddDate(0, 0, -1)
			} else if word == "позавчера" {
				now = now.AddDate(0, 0, -2)
			}
		case "день", "дня", "дню":
			diary = true
		case "оценку", "оценка", "оценки", "баллы":
			rating = true
		case "удали", "убери", "сними", "сбрось", "очисти", "удалить", "убрать":
			if operation != "" {
				return unknown, true
			}
			operation = "clear_rating"
		case "поставь", "поставить", "поменяй", "измени", "изменить", "выставь", "установи", "оцени", "переоцени", "запиши", "выставить":
			if operation != "" {
				return unknown, true
			}
			operation = "set_rating"
		default:
			if score != nil {
				return unknown, true
			}
			n, ok := scoreWords[word]
			if !ok {
				var err error
				n, err = strconv.Atoi(word)
				if err != nil || n < 0 || n > 10 || strconv.Itoa(n) != word {
					return unknown, true
				}
			}
			score = &n
		}
	}
	if !rating && !diary && day == "" {
		return unknown, true
	}
	if operation == "clear_rating" {
		if score != nil || !rating {
			return unknown, true
		}
	} else {
		if score == nil {
			return unknown, true
		}
		operation = "set_rating"
	}
	return Draft{Kind: operation, Date: now.Format(time.DateOnly), Rating: score, Recognizer: unknown.Recognizer}, true
}
