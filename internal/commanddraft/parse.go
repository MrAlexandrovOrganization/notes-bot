// Package commanddraft recognizes a narrow set of commands for manual review.
package commanddraft

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Draft contains local calendar values. An empty Time requires manual selection for reminders.
type Draft struct {
	Candidates []Candidate `json:"candidates,omitempty"`
	Selection  string      `json:"selection,omitempty"`
	Recognizer string      `json:"-"`
	Kind       string      `json:"kind"`
	Title      string      `json:"title"`
	Date       string      `json:"date"`
	Time       string      `json:"time"`
}

var (
	reminderPrefix = regexp.MustCompile(`(?i)^(напомни( мне)?|(создай|добавь|поставь) (напоминание|уведомление))([ ,:–—]|$)`)
	taskPrefix     = regexp.MustCompile(`(?i)^((создай|добавь|поставь) (мне )?задачу|запиши в дела|задача)([ ,:–—]|$)`)
	dayToken       = regexp.MustCompile(`(?i)(^|[ ,])(на )?(завтра|сегодня)([ ,]|$)`)
	spokenClock    = regexp.MustCompile(`(?i)(^|[ ,])(в|на) ([0-9]{1,2})\.([0-9]{2})([ ,.]|$)`)
	clockToken     = regexp.MustCompile(`(?i)(^|[ ,])(в |на )?([0-9]{1,2}:[0-9]{2})([ ,.]|$)`)
	offsetToken    = regexp.MustCompile(`(?i)(^|[ ,])через ([0-9]{1,5}) минут(у|ы)?([ ,]|$)`)
	unsupported    = regexp.MustCompile(`(?i)(^|[^\pL\pN])(не|через|послезавтра|напомни|создай|добавь|поставь|ежедневно)([^\pL\pN]|$)`)
)

func clean(s string) string {
	return strings.Trim(strings.Join(strings.Fields(s), " "), " ,:–—")
}

// Parse uses the location of now. It does not resolve references or perform writes.
func Parse(text string, now time.Time) Draft {
	source := strings.Join(strings.Fields(text), " ")
	unknown := Draft{Kind: "unknown", Title: source, Date: now.Format(time.DateOnly)}
	if draft, handled := parseCompletion(unknown, now); handled {
		return draft
	}
	draft := unknown
	rest := source
	switch {
	case reminderPrefix.MatchString(source):
		draft.Kind = "reminder"
		rest = clean(reminderPrefix.ReplaceAllString(source, ""))
	case taskPrefix.MatchString(source):
		draft.Kind = "task"
		rest = clean(taskPrefix.ReplaceAllString(source, ""))
	default:
		return parseReport(unknown, now)
	}
	take := func(pattern *regexp.Regexp) string {
		loc := pattern.FindStringIndex(rest)
		if loc == nil {
			return ""
		}
		match := rest[loc[0]:loc[1]]
		rest = clean(rest[:loc[0]] + " " + rest[loc[1]:])
		return match
	}
	if draft.Kind == "reminder" {
		// Whisper can render a spoken clock as "в 9.30". Keep bare decimal numbers intact.
		rest = spokenClock.ReplaceAllString(rest, "${1}${2} ${3}:${4}${5}")
	}
	day := take(dayToken)
	if strings.Contains(strings.ToLower(day), "завтра") {
		draft.Date = now.AddDate(0, 0, 1).Format(time.DateOnly)
	}
	if offset := take(offsetToken); offset != "" {
		minutes, err := strconv.Atoi(offsetToken.FindStringSubmatch(offset)[2])
		if err != nil || minutes < 1 || day != "" || draft.Kind != "reminder" {
			return unknown
		}
		target := now.Add(time.Duration(minutes) * time.Minute)
		draft.Date = target.Format(time.DateOnly)
		draft.Time = target.Format("15:04")
	} else if draft.Kind == "reminder" {
		if clock := take(clockToken); clock != "" {
			value, err := time.Parse("15:04", clockToken.FindStringSubmatch(clock)[3])
			if err != nil {
				return unknown
			}
			draft.Time = value.Format("15:04")
		}
	}
	// Tasks have no separate time field. Keep a clock in their title.
	if unsupported.MatchString(rest) || dayToken.MatchString(rest) || (draft.Kind == "reminder" && clockToken.MatchString(rest)) {
		return unknown
	}
	draft.Title = rest
	return draft
}
