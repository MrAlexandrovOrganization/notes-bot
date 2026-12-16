package webapp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"notes-bot/internal/pomodoro"
)

type memoryTimer struct {
	state pomodoro.Snapshot
	owner int64
}

func (s *memoryTimer) Read(_ context.Context, id int64) (pomodoro.Snapshot, error) {
	if s.owner != id {
		return pomodoro.Snapshot{}, nil
	}
	return s.state, nil
}
func (s *memoryTimer) Save(_ context.Context, id, rev int64, timer pomodoro.Timer) (pomodoro.Snapshot, error) {
	if s.state.Revision != rev {
		return pomodoro.Snapshot{}, pomodoro.ErrConflict
	}
	s.owner = id
	s.state = pomodoro.Snapshot{Revision: rev + 1, Timer: &timer}
	return s.state, nil
}

func TestPomodoroAPI(t *testing.T) {
	a := testApp(t)
	a.Cfg.RootID = 51
	s := &memoryTimer{}
	a.Pomodoro = s
	h := a.NewMobileRouter()
	const path = "/mobile/v1/pomodoro"
	const timer = `{"durations":{"focus":25,"shortBreak":5,"longBreak":15,"cycle":4},"phase":"focus","count":0,"automatic":false,"deadline":1780000000.25}`
	const body = `{"revision":0,"timer":` + timer + `}`
	token := func() string { return a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour)) }
	mac, phone := token(), token()
	require.Equal(t, 401, mobileRequest(h, "GET", path, "", "").Code)
	require.Equal(t, 401, mobileRequest(h, "POST", path, "", body).Code)
	require.JSONEq(t, `{"revision":0,"timer":null}`, mobileRequest(h, "GET", path, mac, "").Body.String())
	for _, pair := range [][2]string{
		{`"revision":0,`, ""}, {`"revision":0`, `"revision":-1`}, {`"count":0,`, ""}, {`"automatic":false,`, ""},
		{`"focus":25`, `"focus":121`}, {`"cycle":4`, `"cycle":0`}, {`"count":0`, `"count":4`},
		{`"phase":"focus"`, `"phase":"other"`}, {`"phase":"focus"`, `"phase":"longBreak"`}, {`"phase":"focus"`, `"phase":"shortBreak"`},
		{`"deadline":`, `"paused":1,"deadline":`}, {`"deadline":`, `"paused":`}, {`"deadline":`, `"user_id":51,"deadline":`},
		{timer, "null"},
	} {
		invalid := strings.Replace(body, pair[0], pair[1], 1)
		require.Equal(t, 400, mobileRequest(h, "POST", path, mac, invalid).Code, invalid)
	}
	got := mobileRequest(h, "POST", path, mac, body)
	require.Equal(t, 200, got.Code)
	require.Equal(t, int64(51), s.owner)
	require.JSONEq(t, `{"revision":1,"timer":`+timer+`}`, got.Body.String())
	require.Equal(t, 409, mobileRequest(h, "POST", path, phone, body).Code)
	require.JSONEq(t, got.Body.String(), mobileRequest(h, "GET", path, phone, "").Body.String())
	var latest pomodoro.Snapshot
	require.NoError(t, json.Unmarshal(got.Body.Bytes(), &latest))
	latest.Timer.Deadline = nil
	paused := 1.5
	latest.Timer.Paused = &paused
	raw, err := json.Marshal(latest)
	require.NoError(t, err)
	require.Equal(t, 200, mobileRequest(h, "POST", path, phone, string(raw)).Code)
	require.Equal(t, 409, mobileRequest(h, "POST", path, mac, string(raw)).Code)
	require.Equal(t, int64(2), s.state.Revision)
	require.Equal(t, latest.Timer, s.state.Timer)
}
