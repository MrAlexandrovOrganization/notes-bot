package features

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	"go.uber.org/zap"

	"notes-bot/internal/taskidentity"
	"notes-bot/internal/telemetry"
)

type TaskState int

const (
	TaskStatePending TaskState = iota
	TaskStateCompleted
	TaskStateRejected
)

type Task struct {
	ID          string
	Revision    uint64
	LastEventID string
	taskidentity.Origin
	Text       string
	State      TaskState
	Index      int
	LineNumber int
}

func (t Task) Completed() bool {
	return t.State == TaskStateCompleted
}

func (t Task) Rejected() bool {
	return t.State == TaskStateRejected
}

func (t Task) Pending() bool {
	return t.State == TaskStatePending
}

func ParseTasks(ctx context.Context, content string) []Task {
	_, span := telemetry.StartSpan(ctx)
	defer span.End()

	logger.Debug("ParseTasks")

	tasks := []Task{}

	parts := strings.Split(content, "---")
	if len(parts) < 4 {
		logger.Warn("invalid format, need at least 3 '---' delimiters for tasks section")
		return tasks
	}

	tasksSection := parts[2]
	lines := strings.Split(tasksSection, "\n")

	taskIndex := 0
	lineOffset := strings.Count(strings.Join(parts[:2], "---")+"---", "\n") + 1

	for i, line := range lines {
		stripped := strings.TrimSpace(line)
		identity := taskidentity.TaskIdentity(stripped)
		stripped = taskidentity.StripTaskIdentity(stripped)

		taskText := ""
		var state TaskState
		if after, ok := strings.CutPrefix(stripped, "- [?]"); ok {
			taskText = strings.TrimSpace(after)
			state = TaskStatePending
		} else if after, ok := strings.CutPrefix(stripped, "- [ ]"); ok {
			taskText = strings.TrimSpace(after)
			state = TaskStatePending
		} else if after, ok := strings.CutPrefix(stripped, "- [x]"); ok {
			taskText = strings.TrimSpace(after)
			state = TaskStateCompleted
		} else if after, ok := strings.CutPrefix(stripped, "- [X]"); ok {
			taskText = strings.TrimSpace(after)
			state = TaskStateCompleted
		} else if after, ok := strings.CutPrefix(stripped, "- [-]"); ok {
			taskText = strings.TrimSpace(after)
			state = TaskStateRejected
		} else {
			continue
		}
		if idx := strings.Index(taskText, "[completion::"); idx != -1 {
			taskText = strings.TrimSpace(taskText[:idx])
		}

		tasks = append(tasks, Task{
			Text:        taskText,
			ID:          identity.ID,
			Revision:    identity.Revision,
			LastEventID: identity.EventID,
			Origin:      identity.Origin,
			State:       state,
			Index:       taskIndex,
			LineNumber:  lineOffset + i,
		})

		taskIndex++
	}

	logger.Info("parsed tasks from content", zap.Int("amount", len(tasks)))

	return tasks
}

func SetTaskStatusContent(ctx context.Context, content string, taskIndex int, newState TaskState) (string, error) {
	_, span := telemetry.StartSpan(ctx)
	defer span.End()

	tasks := ParseTasks(ctx, content)

	if taskIndex < 0 || taskIndex >= len(tasks) {
		return "", fmt.Errorf("invalid task index: %d (total tasks: %d)", taskIndex, len(tasks))
	}

	lineIdx := tasks[taskIndex].LineNumber - 1
	lines := strings.Split(content, "\n")

	if lineIdx < 0 || lineIdx >= len(lines) {
		return "", fmt.Errorf("invalid line number: %d", lineIdx+1)
	}

	line, crlf := strings.CutSuffix(lines[lineIdx], "\r")
	identity := taskidentity.TaskIdentity(line)
	line = taskidentity.StripTaskIdentity(line)

	// ParseTasks already identified the checkbox. A second checkbox-looking
	// sequence anywhere in the title is plain text.
	body := strings.TrimLeftFunc(line, unicode.IsSpace)
	indent := line[:len(line)-len(body)]
	var marker string
	switch newState {
	case TaskStatePending:
		marker = "- [?]"
	case TaskStateCompleted:
		marker = "- [x]"
	case TaskStateRejected:
		marker = "- [-]"
	default:
		return "", fmt.Errorf("invalid task state: %d", newState)
	}
	if tasks[taskIndex].State == newState && !strings.HasPrefix(body, "- [ ]") {
		return "", fmt.Errorf("task already in state %d", newState)
	}
	if len(body) < len(marker) || !strings.HasPrefix(body, "- [") {
		return "", fmt.Errorf("invalid task on line %d", lineIdx+1)
	}
	newLine := indent + marker + body[len(marker):]
	if idx := strings.Index(newLine, "[completion::"); idx != -1 {
		if _, tail, ok := strings.Cut(newLine[idx:], "]"); ok {
			newLine = strings.TrimRight(newLine[:idx], " ") + tail
		}
	}
	if newState == TaskStateCompleted {
		newLine = strings.TrimRight(newLine, " ") + fmt.Sprintf("  [completion:: %s]", time.Now().Format("2006-01-02"))
	}
	if identity.ID != "" {
		newLine = taskidentity.WithTaskIdentity(newLine, identity)
	}
	if crlf {
		newLine += "\r"
	}
	lines[lineIdx] = newLine
	return strings.Join(lines, "\n"), nil
}

func AddTaskContent(ctx context.Context, content string, taskText string) (string, error) {
	_, span := telemetry.StartSpan(ctx)
	defer span.End()

	parts := strings.Split(content, "---")
	if len(parts) < 4 {
		return "", fmt.Errorf("invalid format: need at least 3 '---' delimiters")
	}

	lines := strings.Split(parts[2], "\n")

	lastTaskIdx := -1
	for i, line := range lines {
		stripped := strings.TrimSpace(line)
		if strings.HasPrefix(stripped, "- [?]") || strings.HasPrefix(stripped, "- [ ]") || strings.HasPrefix(stripped, "- [x]") || strings.HasPrefix(stripped, "- [X]") || strings.HasPrefix(stripped, "- [-]") {
			lastTaskIdx = i
		}
	}

	newTask := "- [?] " + taskText

	if lastTaskIdx >= 0 {
		lines = append(lines[:lastTaskIdx+1], append([]string{newTask}, lines[lastTaskIdx+1:]...)...)
	} else {
		if len(lines) > 0 && lines[0] == "" {
			lines = append([]string{lines[0], newTask}, lines[1:]...)
		} else {
			lines = append([]string{newTask}, lines...)
		}
	}

	parts[2] = strings.Join(lines, "\n")
	return strings.Join(parts, "---"), nil
}
