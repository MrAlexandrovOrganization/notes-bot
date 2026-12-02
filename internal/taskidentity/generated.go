package taskidentity

import (
	"fmt"
	"time"

	"github.com/google/uuid"
)

func ReminderTaskOperationID(reminderID int64, fireAt time.Time) string {
	return fmt.Sprintf("reminder:%d:%d", reminderID, fireAt.UnixMicro())
}

func ReminderTaskID(operationID string) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("notes-bot:reminder-task:"+operationID)).String()
}

// AutomationTaskID preserves identifiers for existing rule-generated tasks.
func AutomationTaskID(operationID string) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("notes-bot:automation-task:"+operationID)).String()
}
