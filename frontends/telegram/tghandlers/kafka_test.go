package tghandlers

import (
	"context"
	"testing"

	"notes-bot/frontends/telegram/bot"
	"notes-bot/frontends/telegram/config"
)

func TestDisabledTelegramReminderAcknowledgesWithoutSending(t *testing.T) {
	app := &App{Cfg: &config.Config{DisableTelegramReminders: true}}
	// A nil bot ensures that any attempt to send a message fails the test.
	if err := app.MakeReminderHandler(nil)(context.Background(), bot.ReminderEvent{ReminderID: 1}); err != nil {
		t.Fatalf("disabled delivery must acknowledge the event: %v", err)
	}
}
