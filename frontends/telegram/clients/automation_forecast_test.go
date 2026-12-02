package clients

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPendingReminderTasksMatchesIdentityAndKeepsTheNextOccurrence(t *testing.T) {
	actual := []*Task{{ID: "written", Text: "Same title"}, {ID: "manual", Text: "Same title"}}
	forecast := []PlannedReminderTask{
		{ReminderID: 1, Title: "Same title", TaskID: "written"},
		{ReminderID: 2, Title: "Same title", TaskID: "other"},
		{ReminderID: 1, Title: "Same title", TaskID: "next"},
		{ReminderID: 1, Title: "Same title", TaskID: "later"},
	}
	require.Equal(t, []PlannedReminderTask{forecast[1], forecast[2]}, PendingReminderTasks(actual, forecast))
}
