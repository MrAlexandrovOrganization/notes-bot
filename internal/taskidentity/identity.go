package taskidentity

import (
	"regexp"
	"strconv"
	"strings"
)

const TaskMarkerPrefix = "<!-- notes-bot:task:"

var taskMarker = regexp.MustCompile(`\s+<!-- notes-bot:task:([0-9a-f-]{36}):([0-9]+):([0-9a-f-]{36}|-)(?::reminder:([1-9][0-9]{0,18}))? -->$`)

type Identity struct {
	ID         string
	Revision   uint64
	EventID    string
	ReminderID int64
}

// TaskIdentity is internal metadata; it never becomes the displayed task title.
func TaskIdentity(line string) Identity {
	m := taskMarker.FindStringSubmatch(line)
	if m == nil {
		return Identity{}
	}
	revision, _ := strconv.ParseUint(m[2], 10, 64)
	eventID := m[3]
	if eventID == "-" {
		eventID = ""
	}
	reminderID, err := strconv.ParseInt(m[4], 10, 64)
	if err != nil {
		reminderID = 0
	}
	return Identity{ID: m[1], Revision: revision, EventID: eventID, ReminderID: reminderID}
}
func StripTaskIdentity(line string) string { return taskMarker.ReplaceAllString(line, "") }
func WithTaskIdentity(line string, identity Identity) string {
	eventID := identity.EventID
	if eventID == "" {
		eventID = "-"
	}
	marker := TaskMarkerPrefix + identity.ID + ":" + strconv.FormatUint(identity.Revision, 10) + ":" + eventID
	if identity.ReminderID > 0 {
		marker += ":reminder:" + strconv.FormatInt(identity.ReminderID, 10)
	}
	return strings.TrimRight(StripTaskIdentity(line), " \t") + " " + marker + " -->"
}

// Visible removes internal identity stamps from user-facing note content.
func Visible(content string) string {
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		lines[i] = StripTaskIdentity(line)
	}
	return strings.Join(lines, "\n")
}
