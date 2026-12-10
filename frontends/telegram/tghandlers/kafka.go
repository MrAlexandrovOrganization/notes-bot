package tghandlers

import (
	"context"

	"github.com/mymmrac/telego"
	"go.uber.org/zap"

	"notes-bot/frontends/telegram/bot"
	"notes-bot/frontends/telegram/resources"
	"notes-bot/frontends/telegram/tgfmt"
	"notes-bot/frontends/telegram/tgkeyboards"
)

// MakeReminderHandler returns a Kafka event handler that sends a Telegram notification
// for each fired reminder. The returned func is safe to pass to bot.RunKafkaConsumer.
func (a *App) MakeReminderHandler(tgBot *telego.Bot) func(context.Context, bot.ReminderEvent) error {
	return func(ctx context.Context, ev bot.ReminderEvent) error {
		if a.Cfg.DisableTelegramReminders {
			return nil
		}
		kb := tgkeyboards.ReminderNotification(ev.ReminderID, ev.CreateTask, ev.TodayDate, ev.TaskID)
		text := tgfmt.Join(
			tgfmt.Escape(resources.ReminderNoticePrefix),
			tgfmt.Blockquote(tgfmt.Escape(ev.Title)),
		)
		if err := sendText(ctx, tgBot, ev.UserID, text, &kb, false); err != nil {
			a.Logger.Error("failed to send reminder notification",
				zap.Int64("user_id", ev.UserID),
				zap.Int64("reminder_id", ev.ReminderID),
				zap.Error(err),
			)
			bot.ReminderDeliveryErrors.Add(ctx, 1)
			return err
		}
		// Keep the fired reminder as a separate, immutable message. The menu is
		// deliberately sent afterwards so working with it cannot overwrite the
		// reminder text or its history.
		menu := a.getMainMenuKeyboard(ctx)
		if err := sendText(ctx, tgBot, ev.UserID, tgfmt.Escape("Выбери следующее действие:"), &menu, true); err != nil {
			return err
		}
		a.Logger.Info("sent reminder notification",
			zap.Int64("user_id", ev.UserID),
			zap.Int64("reminder_id", ev.ReminderID),
		)
		return nil
	}
}
