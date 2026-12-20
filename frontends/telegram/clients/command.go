package clients

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"notes-bot/internal/commanddraft"
	"notes-bot/internal/timeutil"
)

const commandPrompt = `Разбери одну команду Notes. task — создать задачу, reminder — создать разовое напоминание. Для отрицания, завершения, нескольких действий или сомнений выбери unknown. title — содержание без команды, даты и времени. day — today или tomorrow. time — HH:MM для напоминания, иначе пустая строка. Не выдумывай время.
Купить завтра хлеб → {"kind":"task","title":"Купить хлеб","day":"tomorrow","time":""}
Пни меня сегодня в 14:30 про посылку → {"kind":"reminder","title":"Посылка","day":"today","time":"14:30"}`

func (c *LLMClient) Command(ctx context.Context, text string, now time.Time, dayStartHour int) (commanddraft.Draft, error) {
	schema := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"kind", "title", "day", "time"},
		"properties": map[string]any{
			"kind":  map[string]any{"type": "string", "enum": []string{"task", "reminder", "unknown"}},
			"day":   map[string]any{"type": "string", "enum": []string{"today", "tomorrow"}},
			"title": map[string]any{"type": "string"},
			"time":  map[string]any{"type": "string", "pattern": "^(([01][0-9]|2[0-3]):[0-5][0-9])?$"},
		}}
	raw, err := c.chat(ctx, commandPrompt, text, schema, 128)
	if err != nil {
		return commanddraft.Draft{}, err
	}
	var fields struct{ Kind, Title, Day, Time string }
	invalid := errors.New("invalid command draft")
	if json.Unmarshal([]byte(raw), &fields) != nil || strings.TrimSpace(fields.Title) == "" || strings.ContainsAny(fields.Title, "\r\n\x00") || len(fields.Title) > 2000 {
		return commanddraft.Draft{}, invalid
	}
	if fields.Kind != "task" && fields.Kind != "reminder" || fields.Kind == "task" && fields.Time != "" {
		return commanddraft.Draft{}, invalid
	}
	if fields.Time != "" {
		clock, err := time.Parse("15:04", fields.Time)
		if err != nil || clock.Format("15:04") != fields.Time {
			return commanddraft.Draft{}, invalid
		}
	}
	date := timeutil.LogicalDayAt(now, dayStartHour)
	switch fields.Day {
	case "tomorrow":
		date = date.AddDate(0, 0, 1)
	case "today":
		if fields.Kind == "reminder" && !commanddraft.HasNamedDay(text) {
			date = now
		}
	default:
		return commanddraft.Draft{}, invalid
	}
	return commanddraft.Draft{Kind: fields.Kind, Title: fields.Title, Time: fields.Time, Date: date.Format(time.DateOnly), Recognizer: "ollama:" + c.model + ":v1"}, nil
}
