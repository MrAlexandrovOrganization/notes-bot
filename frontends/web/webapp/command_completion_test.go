package webapp

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"notes-bot/frontends/telegram/clients"
	"notes-bot/internal/commanddraft"
	"notes-bot/internal/timeutil"
	pb "notes-bot/proto/notes"
)

type completionCore struct {
	*fakeCore
	calls    int
	snapshot clients.Task
	stale    bool
}

func (c *completionCore) SetCheckedTask(_ context.Context, date string, index int, text, id, revision string, state pb.TaskState) (bool, error) {
	c.calls++
	c.snapshot = clients.Task{Index: index, Text: text, ID: id, Revision: revision, State: state}
	if c.stale {
		return false, status.Error(codes.FailedPrecondition, "changed")
	}
	return true, nil
}

func TestReviewTaskCompletion(t *testing.T) {
	for _, scenario := range []string{"confirm", "report", "other", "reject", "ambiguous", "stale", "missing"} {
		t.Run(scenario, func(t *testing.T) {
			a := testApp(t)
			store := new(fakeCommandStore)
			core := &completionCore{fakeCore: newFakeCore(), stale: scenario == "stale"}
			a.Commands, a.Core = store, core
			day := timeutil.TodayDate(a.Cfg.TimezoneOffsetHours, a.Cfg.DayStartHour)
			tasks := []*clients.Task{
				{Index: 0, Text: "Скинуть 50к маме", State: pb.TaskState_TASK_STATE_COMPLETED, Revision: "r"},
				{Index: 1, Text: "Скинуть 100к маме", State: pb.TaskState_TASK_STATE_INCOMPLETE, Revision: "r"},
				{Index: 2, Text: "Скинуть 10к маме", ID: "test", Revision: "r"},
			}
			if scenario == "ambiguous" {
				tasks = append(tasks, &clients.Task{Index: 3, Text: "Скинуть маме денег на билет", Revision: "r"})
			}
			if scenario == "missing" {
				tasks = tasks[:2]
			}
			core.tasks = map[string][]*clients.Task{day: tasks}
			h := a.NewMobileRouter()
			token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
			body, query := `{"text":"Отметь задачу скинуть денег маме выделенной"}`, "скинуть денег маме"
			if scenario == "report" || scenario == "ambiguous" {
				body, query = `{"text":"Я скинул маме денег"}`, "скинуть маме денег"
			}
			if scenario == "other" {
				body = `{"text":"Я скинул папе денег"}`
			}
			result := mobileRequest(h, "POST", "/mobile/v1/commands/preview", token, body)
			require.Equal(t, 200, result.Code)
			require.Zero(t, core.calls)
			d := store.proposed
			if scenario == "other" {
				require.Equal(t, "unknown", d.Kind)
				require.Empty(t, d.Selection)
				return
			}
			require.Equal(t, "complete_task", d.Kind)
			require.Equal(t, query, d.Title)
			path := "/mobile/v1/commands/" + store.id + "/decision"
			if scenario == "reject" {
				require.Equal(t, 200, mobileRequest(h, "POST", path, token, `{"accept":false}`).Code)
				require.Zero(t, core.calls)
				return
			}
			send := func(in commanddraft.Draft) int {
				data, err := json.Marshal(map[string]any{"accept": true, "draft": in})
				require.NoError(t, err)
				return mobileRequest(h, "POST", path, token, string(data)).Code
			}
			final := commanddraft.Draft{Kind: d.Kind, Date: d.Date, Selection: "made-up", Title: "Скинуть 10к маме"}
			require.Equal(t, 400, send(final))
			require.Zero(t, core.calls)
			if scenario == "missing" {
				require.Empty(t, d.Candidates)
				require.Empty(t, d.Selection)
				return
			}
			if scenario == "ambiguous" {
				require.Len(t, d.Candidates, 2)
				require.Empty(t, d.Selection)
			} else {
				require.Len(t, d.Candidates, 1)
				require.Equal(t, d.Candidates[0].Key, d.Selection)
			}
			choice := d.Candidates[len(d.Candidates)-1]
			final.Selection = choice.Key
			final.Title = "changed"
			require.Equal(t, 400, send(final))
			final.Title = choice.Title
			if scenario == "stale" {
				require.Equal(t, 409, send(final))
				require.Equal(t, "failed", store.state)
				return
			}
			require.Equal(t, 200, send(final))
			require.Equal(t, 200, send(final))
			require.Equal(t, 1, core.calls)
			require.Equal(t, clients.Task{Index: choice.Index, Text: choice.Title, Revision: "r", ID: choice.ID, State: pb.TaskState_TASK_STATE_COMPLETED}, core.snapshot)
		})
	}
}
