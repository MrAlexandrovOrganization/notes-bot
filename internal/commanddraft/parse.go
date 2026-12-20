// Package commanddraft recognizes a narrow set of commands for manual review.
package commanddraft

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"notes-bot/internal/timeutil"
)

// Draft contains local calendar values. An empty Time requires manual selection for reminders.
type Draft struct {
	Rating         *int        `json:"rating,omitempty"`
	PreviousRating *int        `json:"previous_rating,omitempty"`
	CreateTask     *bool       `json:"create_task,omitempty"`
	Candidates     []Candidate `json:"candidates,omitempty"`
	Selection      string      `json:"selection,omitempty"`
	Recognizer     string      `json:"-"`
	Kind           string      `json:"kind"`
	Title          string      `json:"title"`
	Date           string      `json:"date"`
	Time           string      `json:"time"`
}

var (
	reminderPrefix = regexp.MustCompile(`(?i)^(напомни( мне)?|(создай|добавь|поставь) (напоминание|уведомление))([ ,:–—]|$)`)
	taskPrefix     = regexp.MustCompile(`(?i)^((создай|добавь|поставь) (мне )?задачу|запиши в дела|задача)([ ,:–—]|$)`)
	dayToken       = regexp.MustCompile(`(?i)(^|[ ,])(на )?(завтра|сегодня)([ ,]|[.!]+$|$)`)
	offsetToken    = regexp.MustCompile(`(?i)(^|[ ,])через ([0-9]{1,5}) минут(у|ы)?([ ,]|$)`)
	unsupported    = regexp.MustCompile(`(?i)(^|[^\pL\pN])(не|через|послезавтра|напомни|создай|добавь|поставь|ежедневно)([^\pL\pN]|$)`)
)

// HasNamedDay distinguishes an explicit day from the model's default "today".
func HasNamedDay(text string) bool {
	return dayToken.MatchString(strings.Join(strings.Fields(text), " "))
}

func clean(s string) string {
	return strings.Trim(strings.Join(strings.Fields(s), " "), " ,:–—")
}

// Parse resolves named days in the diary calendar and intervals from the real local time.
func Parse(text string, now time.Time, dayStartHour int) Draft {
	today := timeutil.LogicalDayAt(now, dayStartHour)
	source := strings.Join(strings.Fields(text), " ")
	unknown := Draft{Kind: "unknown", Title: source, Date: today.Format(time.DateOnly)}
	if draft, handled := parseRating(unknown, today); handled {
		return draft
	}
	if draft, handled := parseCompletion(unknown, today); handled {
		return draft
	}
	draft := unknown
	rest := source
	reminder, linked := ReminderInput(source)
	switch {
	case reminderPrefix.MatchString(reminder):
		draft.CreateTask = &linked
		draft.Kind = "reminder"
		rest = clean(reminderPrefix.ReplaceAllString(reminder, ""))
	case taskPrefix.MatchString(source):
		draft.Kind = "task"
		rest = clean(taskPrefix.ReplaceAllString(source, ""))
	default:
		return parseReport(unknown, today)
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
	day := take(dayToken)
	if strings.Contains(strings.ToLower(day), "завтра") {
		draft.Date = today.AddDate(0, 0, 1).Format(time.DateOnly)
	} else if day == "" && draft.Kind == "reminder" {
		// A clock without a named day ("в 05:00") still refers to the calendar date.
		draft.Date = now.Format(time.DateOnly)
	}
	if draft.Kind == "reminder" {
		var ok bool
		rest, draft.Time, ok = reminderClock(rest, day != "")
		if !ok {
			return unknown
		}
	}
	if offset := take(offsetToken); offset != "" {
		minutes, err := strconv.Atoi(offsetToken.FindStringSubmatch(offset)[2])
		if err != nil || minutes < 1 || draft.Time != "" || day != "" || draft.Kind != "reminder" {
			return unknown
		}
		target := now.Add(time.Duration(minutes) * time.Minute)
		draft.Date = target.Format(time.DateOnly)
		draft.Time = target.Format("15:04")
	}
	// Tasks have no separate time field. Keep a clock in their title.
	if unsupported.MatchString(rest) || dayToken.MatchString(rest) {
		return unknown
	}
	draft.Title = rest
	return draft
}
