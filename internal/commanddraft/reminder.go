package commanddraft

import (
	"regexp"
	"strings"
)

var (
	onlyReminder       = regexp.MustCompile(`(?i)^(?:только|просто) (напомни|уведомление|напоминание|создай уведомление|создай напоминание)([ ,:]|$)`)
	reminderOnlyObject = regexp.MustCompile(`(?i)^(создай|добавь|поставь) только (уведомление|напоминание)([ ,:]|$)`)
	withoutTask        = regexp.MustCompile(`(?i)(^|[ ,.:])(?:без (?:создания )?(?:отдельной )?задачи|(?:и )?не (?:создавай|добавляй) (?:отдельную )?задачу|(?:и )?задачу не (?:создавай|добавляй))([ ,.:!]|$)`)
	linkedPrefix       = regexp.MustCompile(`(?i)^((?:создай|поставь|добавь) (?:уведомление|напоминание)|напомни(?: мне)?) с (?:отдельной )?задачей([ ,.:!]|$)`)
	withTask           = regexp.MustCompile(`(?i)(^|[ ,.:])(?:и (?:создай |добавь )?задачу)([ ,.:!]|$)`)
)

// ReminderInput separates scheduling instructions from the reminder title.
// Keep the original transcript in the review record.
func ReminderInput(text string) (string, bool) {
	text = strings.Join(strings.Fields(text), " ")
	linked := !onlyReminder.MatchString(text) && !reminderOnlyObject.MatchString(text) && !withoutTask.MatchString(text)
	if m := onlyReminder.FindStringSubmatch(text); m != nil {
		text = onlyReminder.ReplaceAllString(text, "$1$2")
		if !reminderPrefix.MatchString(text) {
			text = "Создай " + text
		}
	}
	text = reminderOnlyObject.ReplaceAllString(text, "$1 $2$3")
	text = withoutTask.ReplaceAllString(text, " ")
	text = linkedPrefix.ReplaceAllString(text, "$1 ")
	text = withTask.ReplaceAllString(text, " ")
	return clean(text), linked
}
