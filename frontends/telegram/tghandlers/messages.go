package tghandlers

import (
	"context"
	"fmt"
	"runtime/debug"
	"strconv"
	"strings"

	"github.com/mymmrac/telego"
	"go.opentelemetry.io/otel/attribute"
	"go.uber.org/zap"

	"notes-bot/frontends/telegram/tgfmt"
	"notes-bot/frontends/telegram/tgstates"
	"notes-bot/internal/applog"
	"notes-bot/internal/telemetry"
)

type stateTextHandler func(a *App, ctx context.Context, tgBot *telego.Bot, update *telego.Update, chatID, userID int64, text string, uc *tgstates.UserContext)

// replyToStateMessage keeps wizard prompts in one Telegram message. This
// removes obsolete buttons (especially the cancel button) as soon as the user
// advances to the next step.
func (a *App) replyToStateMessage(ctx context.Context, tgBot *telego.Bot, chatID, userID int64, text tgfmt.HTML, keyboard *telego.InlineKeyboardMarkup) error {
	uc, err := a.State.GetContext(ctx, userID)
	if err == nil && uc.LastMessageID != 0 {
		if err := editText(ctx, tgBot, chatID, uc.LastMessageID, text, keyboard); err == nil {
			return nil
		}
	}
	return sendText(ctx, tgBot, chatID, text, keyboard, true)
}

// stateTextHandlers maps each UserState to its text-input handler.
// To add a new state: define the constant in tgstates/context.go, then add an entry here.
// States not listed fall through to handleAppendNote (default note-append behaviour).
var stateTextHandlers = map[tgstates.UserState]stateTextHandler{
	tgstates.StateEnglishMenu:        englishStateText,
	tgstates.StateEnglishInput:       englishStateText,
	tgstates.StateEnglishPreview:     englishStateText,
	tgstates.StateEnglishClarify:     englishStateText,
	tgstates.StateEnglishReview:      englishStateText,
	tgstates.StateAutomationTask:     automationStateText,
	tgstates.StateAutomationStatus:   automationStateText,
	tgstates.StateAutomationText:     automationStateText,
	tgstates.StateAutomationAction:   automationStateText,
	tgstates.StateAutomationTaskText: automationStateText,
	tgstates.StateAutomationDelay:    automationStateText,
	tgstates.StateAutomationRepeat:   automationStateText,
	tgstates.StateAutomationConfirm:  automationStateText,

	tgstates.StateAutomationOccurrence:     automationStateText,
	tgstates.StateAutomationOccurrenceDate: automationStateText,
	tgstates.StateAutomationSourceCalendar: automationStateText,

	tgstates.StateGeoName:         geoStateText,
	tgstates.StateGeoPoint:        geoStateText,
	tgstates.StateGeoRadius:       geoStateText,
	tgstates.StateGeoTitle:        geoStateText,
	tgstates.StateGeoRepeat:       geoStateText,
	tgstates.StateGeoPlaceConfirm: geoStateText,
	tgstates.StateGeoRuleConfirm:  geoStateText,
	tgstates.StateHomeReviewTime:  homeReviewStateText,
	tgstates.StateWaitingRating: func(a *App, ctx context.Context, tgBot *telego.Bot, _ *telego.Update, chatID, userID int64, text string, uc *tgstates.UserContext) {
		a.handleRatingInput(ctx, tgBot, chatID, userID, text, uc.ActiveDate)
	},
	tgstates.StateReminderCreateTitle: func(a *App, ctx context.Context, tgBot *telego.Bot, update *telego.Update, _, userID int64, text string, _ *tgstates.UserContext) {
		a.handleReminderTitleInput(ctx, tgBot, update, userID, text)
	},
	tgstates.StateReminderCreateTime: func(a *App, ctx context.Context, tgBot *telego.Bot, update *telego.Update, _, userID int64, text string, _ *tgstates.UserContext) {
		a.handleReminderParamInput(ctx, tgBot, update, userID, text)
	},
	tgstates.StateReminderCreateDay: func(a *App, ctx context.Context, tgBot *telego.Bot, update *telego.Update, _, userID int64, text string, _ *tgstates.UserContext) {
		a.handleReminderParamInput(ctx, tgBot, update, userID, text)
	},
	tgstates.StateReminderCreateInterval: func(a *App, ctx context.Context, tgBot *telego.Bot, update *telego.Update, _, userID int64, text string, _ *tgstates.UserContext) {
		a.handleReminderParamInput(ctx, tgBot, update, userID, text)
	},
	tgstates.StateReminderCreateDate: func(a *App, ctx context.Context, tgBot *telego.Bot, update *telego.Update, _, userID int64, text string, _ *tgstates.UserContext) {
		a.handleReminderParamInput(ctx, tgBot, update, userID, text)
	},
	tgstates.StateWaitingNewTask: func(a *App, ctx context.Context, tgBot *telego.Bot, _ *telego.Update, chatID, userID int64, text string, uc *tgstates.UserContext) {
		a.handleAddTaskInput(ctx, tgBot, chatID, userID, text, uc.ActiveDate)
	},
	tgstates.StateReminderCreateNL: func(a *App, ctx context.Context, tgBot *telego.Bot, _ *telego.Update, chatID, userID int64, text string, _ *tgstates.UserContext) {
		a.handleReminderNLInput(ctx, tgBot, chatID, userID, text)
	},
	tgstates.StateReminderPostponeInput: func(a *App, ctx context.Context, tgBot *telego.Bot, update *telego.Update, _, userID int64, text string, _ *tgstates.UserContext) {
		a.handleReminderPostponeTextInput(ctx, tgBot, update, userID, text)
	},
	tgstates.StateReminderPostponeTime: func(a *App, ctx context.Context, tgBot *telego.Bot, update *telego.Update, _, userID int64, text string, _ *tgstates.UserContext) {
		a.handleReminderPostponeTimeInput(ctx, tgBot, update, userID, text)
	},
	tgstates.StateSmartInput: func(a *App, ctx context.Context, tgBot *telego.Bot, _ *telego.Update, chatID, userID int64, text string, _ *tgstates.UserContext) {
		a.handleSmartInput(ctx, tgBot, chatID, userID, text)
	},
	tgstates.StateFindNoteInput: func(a *App, ctx context.Context, tgBot *telego.Bot, _ *telego.Update, chatID, userID int64, text string, _ *tgstates.UserContext) {
		a.handleFindInput(ctx, tgBot, chatID, userID, text)
	},
	tgstates.StateAppendToNoteInput: func(a *App, ctx context.Context, tgBot *telego.Bot, _ *telego.Update, chatID, userID int64, text string, _ *tgstates.UserContext) {
		a.handleAppendToNoteInput(ctx, tgBot, chatID, userID, text)
	},
	tgstates.StateAskQuestion: func(a *App, ctx context.Context, tgBot *telego.Bot, _ *telego.Update, chatID, userID int64, text string, _ *tgstates.UserContext) {
		a.handleAskInput(ctx, tgBot, chatID, userID, text)
	},
}

func (a *App) HandleTextMessage(ctx context.Context, tgBot *telego.Bot, update *telego.Update) {
	if update.Message == nil || update.Message.From == nil || update.Message.Text == "" {
		return
	}

	ctx, span := telemetry.StartSpan(ctx)
	defer span.End()

	log := applog.With(ctx, a.Logger)
	userID := update.Message.From.ID
	if !a.authorized(userID) {
		sendText(ctx, tgBot, update.Message.Chat.ID, tgfmt.Escape("⛔ Unauthorized access."), nil, true)
		log.Warn("unauthorized message", zap.Int64("user_id", userID))
		return
	}

	text := strings.TrimSpace(update.Message.Text)
	uc, err := a.State.GetContext(ctx, userID)
	if err != nil {
		log.Error("get context", zap.Error(err))
		return
	}
	span.SetAttributes(attribute.String("user.state", string(uc.State)))

	chatID := update.Message.Chat.ID

	defer func() {
		if r := recover(); r != nil {
			log.Error("panic in text handler", zap.Any("recover", r), zap.String("stack", string(debug.Stack())))
			sendText(ctx, tgBot, chatID, tgfmt.Escape("❌ Произошла внутренняя ошибка."), nil, true)
		}
	}()

	if h, ok := stateTextHandlers[uc.State]; ok {
		h(a, ctx, tgBot, update, chatID, userID, text, uc)
	} else {
		a.handleAppendNote(ctx, tgBot, chatID, userID, text, uc.ActiveDate)
	}
}

func (a *App) handleRatingInput(ctx context.Context, tgBot *telego.Bot, chatID, userID int64, text, activeDate string) {
	ctx, span := telemetry.StartSpan(ctx, attribute.String("note.date", activeDate))
	defer span.End()

	log := applog.With(ctx, a.Logger)
	rating, err := strconv.Atoi(text)
	if err != nil || rating < 0 || rating > 10 {
		sendText(ctx, tgBot, chatID, tgfmt.Escape("❌ Оценка должна быть от 0 до 10. Попробуйте снова."), nil, true)
		return
	}

	ok, err := a.Core.UpdateRating(ctx, activeDate, rating)
	if err != nil || !ok {
		sendText(ctx, tgBot, chatID, tgfmt.Escape("❌ Ошибка при сохранении оценки."), nil, true)
		return
	}

	a.updateState(ctx, userID, func(uc *tgstates.UserContext) {
		uc.State = tgstates.StateIdle
	})
	kb := a.getMainMenuKeyboard(ctx)
	sendText(ctx, tgBot, chatID, tgfmt.Escape(fmt.Sprintf("✅ Оценка %d сохранена!", rating)), &kb, true)
	log.Info("user set rating", zap.Int64("user_id", userID), zap.Int("rating", rating))
}

func (a *App) handleAddTaskInput(ctx context.Context, tgBot *telego.Bot, chatID, userID int64, text, activeDate string) {
	ctx, span := telemetry.StartSpan(ctx, attribute.String("note.date", activeDate))
	defer span.End()

	log := applog.With(ctx, a.Logger)
	ok, err := a.Core.AddTask(ctx, activeDate, text)
	if err != nil || !ok {
		sendText(ctx, tgBot, chatID, tgfmt.Escape("❌ Ошибка при добавлении задачи."), nil, true)
		return
	}
	a.updateState(ctx, userID, func(uc *tgstates.UserContext) {
		uc.State = tgstates.StateTasksView
	})

	text_to_send := tgfmt.Join(
		tgfmt.Escape("✅ Задача добавлена: "),
		tgfmt.Blockquote(tgfmt.Escape(text)),
	)
	sendText(ctx, tgBot, chatID, text_to_send, nil, true)

	kb := a.getMainMenuKeyboard(ctx)
	sendText(ctx, tgBot, chatID, tgfmt.Escape("Используйте кнопку \"Задачи\" для просмотра."), &kb, true)
	log.Info("user added task", zap.Int64("user_id", userID))
}

func (a *App) handleAppendNote(ctx context.Context, tgBot *telego.Bot, chatID, userID int64, text, activeDate string) {
	ctx, span := telemetry.StartSpan(ctx, attribute.String("note.date", activeDate))
	defer span.End()

	log := applog.With(ctx, a.Logger)
	ok, err := a.Core.AppendToNote(ctx, activeDate, text)
	if err != nil || !ok {
		sendText(ctx, tgBot, chatID, tgfmt.Escape("❌ Ошибка при сохранении текста."), nil, true)
		return
	}
	kb := a.getMainMenuKeyboard(ctx)
	text_to_send := tgfmt.Join(
		tgfmt.Escape("✅ Текст добавлен в заметку "),
		tgfmt.Code(tgfmt.Escape(activeDate)),
	)
	sendText(ctx, tgBot, chatID, text_to_send, &kb, true)
	log.Info("user appended text", zap.Int64("user_id", userID))
}
