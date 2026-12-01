package automations

import (
	"time"

	pb "notes-bot/proto/automation/v1"
)

func validOccurrence(filter *pb.TaskOccurrence) bool {
	if filter == nil {
		return true
	}
	switch day := filter.GetDay().(type) {
	case *pb.TaskOccurrence_Date:
		date, err := time.Parse(time.DateOnly, day.Date)
		return err == nil && date.Year() > 0
	case *pb.TaskOccurrence_Weekday:
		return day.Weekday >= pb.TaskWeekday_TASK_WEEKDAY_MONDAY && day.Weekday <= pb.TaskWeekday_TASK_WEEKDAY_SUNDAY
	default:
		return false
	}
}

func generatedOccurrence(r *pb.Rule) (*pb.TaskOccurrence, bool) {
	if trigger := r.GetReminderTaskStatus(); trigger != nil {
		return trigger.GetOccurrence(), true
	}
	if trigger := r.GetAutomationTaskStatus(); trigger != nil {
		return trigger.GetOccurrence(), true
	}
	return nil, false
}

func matchesOccurrence(filter *pb.TaskOccurrence, task *pb.TaskStatusChanged) bool {
	if filter == nil {
		return true
	}
	date := task.GeneratedTaskDate
	if date == "" {
		// Earlier reminder tasks kept only the reminder ID.
		date = task.Date
	}
	day, err := time.Parse("02-Jan-2006", date)
	if err != nil {
		return false
	}
	switch selected := filter.GetDay().(type) {
	case *pb.TaskOccurrence_Date:
		return day.Format(time.DateOnly) == selected.Date
	case *pb.TaskOccurrence_Weekday:
		return pb.TaskWeekday((int(day.Weekday())+6)%7+1) == selected.Weekday
	default:
		return false
	}
}
