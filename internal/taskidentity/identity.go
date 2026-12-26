package taskidentity

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const TaskMarkerPrefix = "<!-- notes-bot:task:"

func ValidTitle(text string) bool {
	return utf8.ValidString(text) && utf8.RuneCountInString(text) <= 500 && strings.TrimSpace(text) != "" &&
		!strings.ContainsAny(text, "\r\n\x00") && !strings.Contains(text, "---") &&
		!strings.Contains(text, "<!-- notes-bot:") && !strings.Contains(text, "[completion::")
}

var taskMarker = regexp.MustCompile(`\s+<!-- notes-bot:task:([0-9a-f-]{36}):([0-9]+):([0-9a-f-]{36}|-)(?::(reminder|automation):([1-9][0-9]{0,18})(?::([0-9]{2}-[A-Z][a-z]{2}-[0-9]{4}))?)? -->$`)

type Origin struct {
	ReminderID        int64
	AutomationRuleID  int64
	GeneratedTaskDate string
}

type Identity struct {
	ID       string
	Revision uint64
	EventID  string
	Origin
}

// TaskIdentity is internal metadata; it never becomes the displayed task title.
func TaskIdentity(line string) Identity {
	m := taskMarker.FindStringSubmatch(strings.TrimSuffix(line, "\r"))
	if m == nil {
		return Identity{}
	}
	revision, _ := strconv.ParseUint(m[2], 10, 64)
	eventID := m[3]
	if eventID == "-" {
		eventID = ""
	}
	identity := Identity{ID: m[1], Revision: revision, EventID: eventID}
	if sourceID, err := strconv.ParseInt(m[5], 10, 64); err == nil {
		switch m[4] {
		case "reminder":
			identity.Origin = Origin{ReminderID: sourceID, GeneratedTaskDate: m[6]}
		case "automation":
			if m[6] != "" {
				identity.Origin = Origin{AutomationRuleID: sourceID, GeneratedTaskDate: m[6]}
			}
		}
	}
	return identity
}
func StripTaskIdentity(line string) string {
	body := strings.TrimSuffix(line, "\r")
	return taskMarker.ReplaceAllString(body, "") + line[len(body):]
}
func WithTaskIdentity(line string, identity Identity) string {
	eventID := identity.EventID
	if eventID == "" {
		eventID = "-"
	}
	marker := TaskMarkerPrefix + identity.ID + ":" + strconv.FormatUint(identity.Revision, 10) + ":" + eventID
	switch {
	case identity.ReminderID > 0:
		marker += ":reminder:" + strconv.FormatInt(identity.ReminderID, 10)
	case identity.AutomationRuleID > 0:
		marker += ":automation:" + strconv.FormatInt(identity.AutomationRuleID, 10)
	}
	if identity.GeneratedTaskDate != "" {
		marker += ":" + identity.GeneratedTaskDate
	}
	body := strings.TrimSuffix(line, "\r")
	return strings.TrimRight(StripTaskIdentity(body), " \t") + " " + marker + " -->" + line[len(body):]
}

// Visible removes internal identity stamps from user-facing note content.
func Visible(content string) string {
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		lines[i] = StripTaskIdentity(line)
	}
	return strings.Join(lines, "\n")
}
