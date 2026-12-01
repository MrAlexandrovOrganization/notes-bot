package automations

import (
	"testing"

	"github.com/stretchr/testify/require"
	pb "notes-bot/proto/automation/v1"
)

func TestOccurrenceUsesOriginalNoteDay(t *testing.T) {
	task := &pb.TaskStatusChanged{Date: "02-Dec-2026", GeneratedTaskDate: "30-Nov-2026"}
	exact := &pb.TaskOccurrence{Day: &pb.TaskOccurrence_Date{Date: "2026-11-30"}}
	monday := &pb.TaskOccurrence{Day: &pb.TaskOccurrence_Weekday{Weekday: pb.TaskWeekday_TASK_WEEKDAY_MONDAY}}
	wednesday := &pb.TaskOccurrence{Day: &pb.TaskOccurrence_Weekday{Weekday: pb.TaskWeekday_TASK_WEEKDAY_WEDNESDAY}}
	require.True(t, matchesOccurrence(nil, task))
	require.True(t, matchesOccurrence(exact, task))
	require.True(t, matchesOccurrence(monday, task))
	require.False(t, matchesOccurrence(wednesday, task))

	legacy := &pb.TaskStatusChanged{ReminderId: 42, Date: task.Date}
	require.True(t, matchesOccurrence(wednesday, legacy))
	require.False(t, matchesOccurrence(exact, legacy))
	require.False(t, validOccurrence(&pb.TaskOccurrence{}))
	require.False(t, validOccurrence(&pb.TaskOccurrence{Day: &pb.TaskOccurrence_Date{Date: "2026-02-29"}}))
	require.False(t, validOccurrence(&pb.TaskOccurrence{Day: &pb.TaskOccurrence_Weekday{Weekday: 8}}))
}
