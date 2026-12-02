package tgkeyboards

import (
	"fmt"

	"github.com/mymmrac/telego"

	"notes-bot/frontends/telegram/resources"
	"notes-bot/frontends/telegram/tgstates"
	pb "notes-bot/proto/automation/v1"
)

func AutomationCancel() *telego.InlineKeyboardMarkup {
	return GeoKeyboard(GeoButton(resources.GeoCancel, "automation:list:0"))
}
func AutomationRules(rules []*pb.Rule, page int) *telego.InlineKeyboardMarkup {
	const size = 6
	pages := max(1, (len(rules)+size-1)/size)
	page = max(0, min(page, pages-1))
	var rows [][]telego.InlineKeyboardButton
	for _, r := range rules[page*size : min(len(rules), (page+1)*size)] {
		label := short(r.TaskTitle)
		if trigger := r.GetReminderTaskStatus(); trigger != nil {
			label = "🔔 " + resources.AutomationOccurrenceLabel(trigger.GetOccurrence()) + " · " + label
		} else if trigger := r.GetAutomationTaskStatus(); trigger != nil {
			label = "⚡ " + resources.AutomationOccurrenceLabel(trigger.GetOccurrence()) + " · " + label
		}
		if !r.Armed {
			label = "✓ " + label
		}
		rows = append(rows, GeoButton(label, fmt.Sprintf("automation:view:%d", r.Id)))
	}
	if page > 0 {
		rows = append(rows, GeoButton("◀", fmt.Sprintf("automation:list:%d", page-1)))
	}
	if page+1 < pages {
		rows = append(rows, GeoButton("▶", fmt.Sprintf("automation:list:%d", page+1)))
	}
	rows = append(rows, GeoButton(resources.AutomationNew, "automation:new"), GeoButton(resources.AutomationHistory, "automation:history"), GeoButton(resources.GeoBack, "menu:back"))
	return GeoKeyboard(rows...)
}
func AutomationTasks(date string, tasks []tgstates.AutomationChoice, page int) *telego.InlineKeyboardMarkup {
	const size = 6
	pages := max(1, (len(tasks)+size-1)/size)
	page = max(0, min(page, pages-1))
	var rows [][]telego.InlineKeyboardButton
	for _, t := range tasks[page*size : min(len(tasks), (page+1)*size)] {
		if t.ReminderID != 0 {
			label := "🕒 " + t.FireTime + " · " + short(t.Text)
			rows = append(rows, GeoButton(label, fmt.Sprintf("automation:planned:%d:%s", t.ReminderID, date)))
		} else {
			rows = append(rows, GeoButton("📋 "+short(t.Text), fmt.Sprintf("automation:task:%d:%s", t.Index, date)))
		}
	}
	if page > 0 {
		rows = append(rows, GeoButton("◀", fmt.Sprintf("automation:tasks:%d", page-1)))
	}
	if page+1 < pages {
		rows = append(rows, GeoButton("▶", fmt.Sprintf("automation:tasks:%d", page+1)))
	}
	rows = append(rows,
		GeoButton(resources.AutomationChooseDate, "automation:calendar"),
		GeoButton(resources.AutomationSavedRules, "automation:list:0"),
		GeoButton(resources.AutomationHistory, "automation:history"),
		GeoButton(resources.GeoBack, "menu:back"),
	)
	return GeoKeyboard(rows...)
}
func AutomationStatuses() *telego.InlineKeyboardMarkup {
	return GeoKeyboard(GeoButton(resources.AutomationCompleted, "automation:status:2"), GeoButton(resources.AutomationRejected, "automation:status:3"), GeoButton(resources.AutomationPending, "automation:status:1"), GeoButton(resources.GeoCancel, "automation:list:0"))
}
func AutomationOccurrences(selectedDate string) *telego.InlineKeyboardMarkup {
	var rows [][]telego.InlineKeyboardButton
	if selectedDate != "" {
		rows = append(rows, GeoButton(resources.AutomationSelectedOccurrence(selectedDate), "automation:occurrence:selected"))
	}
	rows = append(rows, append(GeoButton(resources.AutomationOccurrenceAny, "automation:occurrence:any"), GeoButton(resources.AutomationOccurrenceExact, "automation:occurrence:date")...))
	for weekday := int32(1); weekday <= 7; weekday += 2 {
		row := GeoButton(resources.AutomationWeekdayLabel(weekday), fmt.Sprintf("automation:occurrence:%d", weekday))
		if weekday < 7 {
			row = append(row, GeoButton(resources.AutomationWeekdayLabel(weekday+1), fmt.Sprintf("automation:occurrence:%d", weekday+1))...)
		}
		rows = append(rows, row)
	}
	return GeoKeyboard(append(rows, GeoButton(resources.GeoCancel, "automation:list:0"))...)
}
func AutomationActions() *telego.InlineKeyboardMarkup {
	return GeoKeyboard(
		GeoButton(resources.AutomationNotify, "automation:action:notify"),
		GeoButton(resources.AutomationCreateTask, "automation:action:task"),
		GeoButton(resources.AutomationBoth, "automation:action:both"),
		GeoButton(resources.GeoCancel, "automation:list:0"),
	)
}
func AutomationFrequency() *telego.InlineKeyboardMarkup {
	return GeoKeyboard(GeoButton(resources.AutomationOnce, "automation:repeat:once"), GeoButton(resources.AutomationRepeat, "automation:repeat:always"), GeoButton(resources.GeoCancel, "automation:list:0"))
}

func AutomationSave() *telego.InlineKeyboardMarkup {
	return GeoKeyboard(GeoButton(resources.GeoSave, "automation:save"), GeoButton(resources.GeoCancel, "automation:list:0"))
}
