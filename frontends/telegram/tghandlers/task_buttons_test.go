package tghandlers

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/mymmrac/telego"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"notes-bot/frontends/telegram/clients"
	"notes-bot/frontends/telegram/resources"
	"notes-bot/frontends/telegram/tgkeyboards"
	"notes-bot/frontends/telegram/tgstates"
	pb "notes-bot/proto/notes"
)

type buttonCore struct {
	clients.CoreService
	task     clients.Task
	writes   int
	writeErr error
}

func (c *buttonCore) GetTasks(context.Context, string) ([]*clients.Task, error) {
	return []*clients.Task{&c.task}, nil
}

func (c *buttonCore) SetCheckedTask(_ context.Context, date string, index int, text, id, revision string, state pb.TaskState) (bool, error) {
	c.writes++
	if c.writeErr != nil {
		return false, c.writeErr
	}
	if date != "15-Dec-2026" || index != c.task.Index || text != c.task.Text || id != c.task.ID || revision != c.task.Revision {
		return false, nil
	}
	c.task.State = state
	return true, nil
}

func TestTaskButtonSnapshot(t *testing.T) {
	const date = "15-Dec-2026"
	task := clients.Task{ID: "first", Text: strings.Repeat("дело", 100), Revision: "old"}
	core := &buttonCore{task: task}
	app := &App{Core: core}
	button := tgkeyboards.TaskCallback(date, &task)
	require.LessOrEqual(t, len(button), 64)
	for _, alter := range []func(*clients.Task){
		func(t *clients.Task) { t.ID = "second" },
		func(t *clients.Task) { t.Text = "other" },
		func(t *clients.Task) { t.State = pb.TaskState_TASK_STATE_COMPLETED },
		func(t *clients.Task) { t.Revision = "new" },
		func(t *clients.Task) { t.Index++ },
	} {
		core.task = task
		alter(&core.task)
		changed, err := app.applyTaskButton(t.Context(), date, button)
		require.NoError(t, err)
		require.False(t, changed)
	}
	core.task = task
	changed, err := app.applyTaskButton(t.Context(), "16-Dec-2026", button)
	require.NoError(t, err)
	require.False(t, changed)
	require.Zero(t, core.writes)
	for _, id := range []string{"first", ""} {
		core.task.ID = id
		for _, next := range []pb.TaskState{pb.TaskState_TASK_STATE_COMPLETED, pb.TaskState_TASK_STATE_INCOMPLETE, pb.TaskState_TASK_STATE_PENDING} {
			data := tgkeyboards.TaskCallback(date, &core.task)
			changed, err = app.applyTaskButton(t.Context(), date, data)
			require.NoError(t, err)
			require.True(t, changed)
			require.Equal(t, next, core.task.State)
			changed, err = app.applyTaskButton(t.Context(), date, data)
			require.NoError(t, err)
			require.False(t, changed)
		}
	}
	require.Equal(t, 6, core.writes)
}

func TestStaleTaskButtonsRefreshList(t *testing.T) {
	core := &buttonCore{task: clients.Task{ID: "other", Text: "current"}}
	state := &noteFlowState{value: tgstates.UserContext{ActiveDate: "15-Dec-2026", TaskPage: 1}}
	app := &App{Core: core, State: state, Logger: zap.NewNop()}
	transport := &noteFlowHTTP{}
	bot, err := telego.NewBot("123:"+strings.Repeat("a", 35), telego.WithHTTPClient(&http.Client{Transport: transport}), telego.WithDiscardLogger())
	require.NoError(t, err)
	for _, data := range []string{"task:toggle:0", "task:accept:0", "task:reject:0", "task:set:obsolete"} {
		query := &telego.CallbackQuery{Data: data, Message: &telego.Message{MessageID: 1, Chat: telego.Chat{ID: 1}}}
		require.NoError(t, app.handleTaskAction(t.Context(), bot, query, 1, strings.Split(data, ":")))
		require.NotEmpty(t, transport.forms)
		form := transport.forms[len(transport.forms)-1]
		require.Contains(t, form.Get("text"), resources.TasksChanged)
		require.Contains(t, form.Get("reply_markup"), "current")
		require.Zero(t, core.writes)
	}
}

func TestTaskWriteConflictRefreshesButTransportErrorsSurface(t *testing.T) {
	core := &buttonCore{task: clients.Task{ID: "first", Text: "item", Revision: "old"}}
	app := &App{Core: core}
	const date = "15-Dec-2026"
	data := tgkeyboards.TaskCallback(date, &core.task)
	for _, code := range []codes.Code{codes.FailedPrecondition, codes.NotFound, codes.Aborted, codes.Unavailable} {
		core.writeErr = status.Error(code, "write failed")
		changed, err := app.applyTaskButton(t.Context(), date, data)
		require.False(t, changed)
		if code == codes.Unavailable {
			require.ErrorIs(t, err, core.writeErr)
		} else {
			require.NoError(t, err)
		}
	}
}
