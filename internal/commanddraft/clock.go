package commanddraft

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var hours = map[string]int{
	"час": 1, "один": 1, "два": 2, "три": 3, "четыре": 4, "пять": 5, "шесть": 6,
	"семь": 7, "восемь": 8, "девять": 9, "десять": 10, "одиннадцать": 11, "двенадцать": 12,
}

// Clock expressions share one grammar for typed text and transcripts.
// Check the right boundary separately so adjacent times cannot hide each other.
var clockPhrase = regexp.MustCompile(`(?i)(?:^|[ ,])` +
	`(?:(где[- ]то|примерно|приблизительно) )?(?:(в|на) )?` +
	`(?:([0-9]{1,2})([:.])([0-9]{2})(?: (утра|дня|вечера|ночи))?|` +
	`([0-9]{1,2}|[а-яё]+)(?: (часов|часа|час))? (утра|дня|вечера|ночи))`)

func clockValue(hour, minute, period string) (string, bool) {
	h, err := strconv.Atoi(hour)
	if err != nil {
		h = hours[hour]
	}
	m := 0
	if minute != "" {
		m, _ = strconv.Atoi(minute)
	}
	if h > 23 || m > 59 {
		return "", false
	}
	if period != "" {
		if h < 1 || h > 12 {
			return "", false
		}
		h %= 12
		if period == "дня" || period == "вечера" {
			h += 12
		}
	}
	return fmt.Sprintf("%02d:%02d", h, m), true
}

func reminderClock(text string, dated bool) (title, clock string, ok bool) {
	title = text
	for _, loc := range clockPhrase.FindAllStringSubmatchIndex(text, -1) {
		start, end := loc[0], loc[1]
		if end < len(text) && strings.IndexByte(" ,.!:", text[end]) < 0 {
			continue
		}
		field := func(i int) string {
			if loc[i*2] < 0 {
				return ""
			}
			return strings.ToLower(text[loc[i*2]:loc[i*2+1]])
		}
		approx, prep := field(1), field(2)
		hour, sep, minute, period := field(3), field(4), field(5), field(6)
		if sep == "." && prep == "" { // Keep bare decimals in the title.
			continue
		}
		if sep == "" {
			hour, period = field(7), field(9)
			if _, err := strconv.Atoi(hour); err != nil && hours[hour] == 0 {
				continue
			}
			// A duration in the body ("еда на три дня") is not a clock.
			// Accept the ambiguous form only in an approximate, dated time slot.
			bareDay := period == "дня" && field(8) == "" && hour != "час" && prep != "в"
			scheduled := dated && start == 0 && approx != "" && prep == "на"
			if bareDay && !scheduled {
				continue
			}
		}
		if clock != "" {
			return "", "", false
		}
		clock, ok = clockValue(hour, minute, period)
		if !ok {
			return "", "", false
		}
		title = clean(text[:start] + " " + strings.TrimLeft(text[end:], " ,.!:–—"))
	}
	return title, clock, true
}
