package tghandlers

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/mymmrac/telego"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"notes-bot/frontends/telegram/clients"
	"notes-bot/frontends/telegram/tgkeyboards"
)

func TestAcknowledgedReminderText_PreservesTitleHighlighting(t *testing.T) {
	got := acknowledgedReminderText("Купить <молоко> & хлеб")
	assert.Equal(t, "🔔 Напоминание: <blockquote>Купить &lt;молоко&gt; &amp; хлеб</blockquote>\n\n✅ Принято!", string(got))
}

type reminderCompletionCore struct {
	clients.CoreService
	date, taskID string
}

func (c *reminderCompletionCore) CompleteTaskByID(_ context.Context, date, taskID string) (bool, error) {
	c.date, c.taskID = date, taskID
	return true, nil
}

func TestReminderNotificationCompletesTaskByID(t *testing.T) {
	transport := &noteFlowHTTP{}
	b, err := telego.NewBot("123:"+strings.Repeat("a", 35), telego.WithHTTPClient(&http.Client{Transport: transport}), telego.WithDiscardLogger())
	require.NoError(t, err)
	core := &reminderCompletionCore{}
	app := &App{Core: core}
	const date = "30-Nov-2026"
	taskID := uuid.NewString()
	keyboard := tgkeyboards.ReminderNotification(42, true, date, taskID)
	callback := keyboard.InlineKeyboard[0][0].CallbackData
	require.LessOrEqual(t, len(callback), 64)
	require.Contains(t, callback, "reminder:done_task:"+date)
	q := &telego.CallbackQuery{Message: &telego.Message{MessageID: 1, Chat: telego.Chat{ID: 101}, Text: "🔔 Напоминание: <Pay>"}}
	require.NoError(t, app.handleReminderAction(t.Context(), b, q, 101, strings.Split(callback, ":")))
	require.Equal(t, date, core.date)
	require.Equal(t, taskID, core.taskID)
	require.Equal(t, "🔔 Напоминание: <blockquote>&lt;Pay&gt;</blockquote>\n\n✅ Принято!", transport.forms[len(transport.forms)-1].Get("text"))
}
