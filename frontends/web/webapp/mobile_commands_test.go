package webapp

import (
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"notes-bot/frontends/telegram/clients"
	"notes-bot/internal/commanddraft"
	"notes-bot/internal/commandstore"
	pb "notes-bot/proto/notifications"
	whisperpb "notes-bot/proto/whisper"
)

type fakeCommandStore struct {
	id, text, state string
	audio           []byte
	proposed, final commanddraft.Draft
}

func (s *fakeCommandStore) Create(_ context.Context, id, text string, audio []byte, draft commanddraft.Draft) error {
	s.id, s.text, s.audio, s.proposed, s.state = id, text, audio, draft, "pending"
	return nil
}
func (s *fakeCommandStore) Decide(_ context.Context, id string, accept bool, draft commanddraft.Draft) (string, error) {
	if id != s.id {
		return "", commandstore.ErrNotFound
	}
	if s.state != "pending" {
		return s.state, nil
	}
	if !accept {
		s.state = "rejected"
		return s.state, nil
	}
	s.final, s.state = draft, "applying"
	return "claimed", nil
}
func (s *fakeCommandStore) Finish(_ context.Context, _ string, success bool) error {
	s.state = "failed"
	if success {
		s.state = "applied"
	}
	return nil
}

type commandNotifications struct {
	*fakeNotifications
	calls       int
	title, kind string
	params      *pb.ScheduleParams
	task        bool
}

func (n *commandNotifications) CreateReminder(_ context.Context, _ int64, title, kind string, params *pb.ScheduleParams, task bool) (*clients.ReminderInfo, error) {
	n.calls++
	n.title, n.kind, n.params, n.task = title, kind, params, task
	return &clients.ReminderInfo{ID: 1}, n.createErr
}

func TestMobileCommandReview(t *testing.T) {
	const preview = "/mobile/v1/commands/preview"
	const text = "Создай задачу на завтра купить хлеб"
	const body = `{"text":"` + text + `"}`
	const task = `{"accept":true,"draft":{"kind":"task","date":"2030-01-08","title":"купить сыр"}}`
	const reminder = `{"accept":true,"draft":{"kind":"reminder","date":"2099-01-08","time":"09:30","title":"забрать заказ"}}`
	const reject = `{"accept":false}`
	for _, tc := range []struct{ name, decision, state string }{
		{"reject", reject, "rejected"},
		{"correct title and date", task, "applied"},
		{"switch to reminder", reminder, "applied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testApp(t)
			a.Cfg.TimezoneOffsetHours = 3
			store := new(fakeCommandStore)
			core := &mobileCore{fakeCore: newFakeCore(), seen: map[string]string{}}
			notifications := &commandNotifications{fakeNotifications: &fakeNotifications{}}
			a.Commands, a.Core, a.Notifications = store, core, notifications
			h := a.NewMobileRouter()
			token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
			require.Equal(t, 401, mobileRequest(h, "POST", preview, "", body).Code)
			require.Empty(t, store.id)
			w := mobileRequest(h, "POST", preview, token, body)
			require.Equal(t, 200, w.Code)
			var response struct {
				ID, Text string
				Draft    commanddraft.Draft
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
			require.NotEmpty(t, response.ID)
			require.Equal(t, store.id, response.ID)
			require.Equal(t, text, store.text)
			require.Equal(t, text, response.Text)
			require.Equal(t, store.proposed, response.Draft)
			require.Equal(t, "купить хлеб", response.Draft.Title)
			require.Equal(t, "task", response.Draft.Kind)
			path := "/mobile/v1/commands/" + response.ID + "/decision"
			require.Equal(t, 401, mobileRequest(h, "POST", path, "", tc.decision).Code)
			for _, invalid := range []string{`{}`, `{"accept":true}`, `{"accept":true,"draft":{"kind":"reminder","date":"2099-01-08","title":"нет времени"}}`} {
				require.Equal(t, 400, mobileRequest(h, "POST", path, token, invalid).Code)
			}
			require.Equal(t, "pending", store.state)
			require.Empty(t, core.ensuredNote)
			require.Zero(t, core.appends)
			require.Zero(t, notifications.calls)
			for range 2 {
				result := mobileRequest(h, "POST", path, token, tc.decision)
				require.Equal(t, 200, result.Code)
				require.JSONEq(t, `{"status":"`+tc.state+`"}`, result.Body.String())
			}
			require.Equal(t, tc.state, store.state)
			opposite := reject
			if tc.decision == reject {
				opposite = task
			}
			require.Equal(t, 409, mobileRequest(h, "POST", path, token, opposite).Code)
			if tc.decision == task {
				require.Equal(t, 1, core.appends)
				require.Equal(t, "task:08-Jan-2030\x00купить сыр", core.seen["mobile-task:"+store.id])
				require.Equal(t, "купить сыр", store.final.Title)
			} else {
				require.Empty(t, core.ensuredNote)
				require.Zero(t, core.appends)
			}
			if tc.decision == reminder {
				require.Equal(t, 1, notifications.calls)
				require.Equal(t, "once", notifications.kind)
				require.Equal(t, "забрать заказ", notifications.title)
				require.Equal(t, "2099-01-08", notifications.params.GetOnce().Date)
				require.EqualValues(t, 9, notifications.params.Hour)
				require.EqualValues(t, 30, notifications.params.Minute)
				require.EqualValues(t, 3, notifications.params.TzOffset)
				require.False(t, notifications.task)
			} else {
				require.Zero(t, notifications.calls)
			}
		})
	}
}

func TestMobileCommandDayBoundary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := testApp(t)
		a.Cfg.TimezoneOffsetHours, a.Cfg.DayStartHour = 3, 7
		store := new(fakeCommandStore)
		a.Commands = store
		a.CommandWhisper = &testCommandWhisper{
			// A request sent at 06:59:59 finishes transcribing at the day boundary.
			onStatus: func() { time.Sleep(time.Second) },
			result:   &clients.JobResult{Status: whisperpb.JobStatus_DONE, Text: "Напомни завтра в девять утра забрать заказ"},
		}
		h := a.NewMobileRouter()
		audio, err := json.Marshal(map[string][]byte{"audio": []byte("0000ftypM4A ")})
		require.NoError(t, err)
		for _, tc := range []struct {
			hour, minute, second int
			tomorrow             string
		}{
			{4, 0, 0, "2026-12-20"},
			{6, 59, 59, "2026-12-20"},
			{7, 0, 0, "2026-12-21"},
		} {
			at := time.Date(2026, 12, 20, tc.hour, tc.minute, tc.second, 0, time.FixedZone("MSK", 3*3600))
			time.Sleep(time.Until(at))
			token := a.signSession(mobileSessionPrefix+newSessionID(), at.Add(time.Hour))
			for _, body := range []string{`{"text":"Создай задачу на завтра купить хлеб"}`, string(audio)} {
				resp := mobileRequest(h, "POST", "/mobile/v1/commands/preview", token, body)
				require.Equal(t, 200, resp.Code)
				require.Equal(t, tc.tomorrow, store.proposed.Date, "%s at %s", store.text, at)
			}
		}
	})
}

func TestMobileCommandVoicePreview(t *testing.T) {
	a := testApp(t)
	store := new(fakeCommandStore)
	a.Commands = store
	const text = "Напомни завтра в 09:30 забрать заказ"
	a.CommandWhisper = &testCommandWhisper{result: &clients.JobResult{Status: whisperpb.JobStatus_DONE, Text: text}}
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	audio := []byte("0000ftypM4A ")
	body, err := json.Marshal(map[string][]byte{"audio": audio})
	require.NoError(t, err)
	result := mobileRequest(a.NewMobileRouter(), "POST", "/mobile/v1/commands/preview", token, string(body))
	require.Equal(t, 200, result.Code)
	require.Equal(t, audio, store.audio)
	require.Equal(t, text, store.text)
	require.Equal(t, "pending", store.state)
	require.Equal(t, "reminder", store.proposed.Kind)
	require.Equal(t, "09:30", store.proposed.Time)
	require.NotNil(t, store.proposed.CreateTask)
	require.True(t, *store.proposed.CreateTask)
}

func (s *fakeCommandStore) Proposal(_ context.Context, id string) (commanddraft.Draft, error) {
	if s.id != id {
		return commanddraft.Draft{}, commandstore.ErrNotFound
	}
	return s.proposed, nil
}

func TestReminderTaskChoice(t *testing.T) {
	for _, tc := range []struct {
		text             string
		proposed, chosen bool
	}{
		{"Напомни завтра в 09:30 забрать заказ", true, true},
		{"Создай уведомление на завтра в 09:30 забрать заказ", true, false},
		{"Напомни завтра в 09:30 забрать заказ, без задачи", false, true},
		{"Создай только уведомление завтра в 09:30 забрать заказ", false, false},
		{"Только уведомление завтра в 09:30 забрать заказ", false, false},
		{"Просто напомни завтра в 09:30 забрать заказ", false, false},
		{"Напомни завтра в 09:30 забрать заказ и не создавай задачу", false, false},
		{"Создай напоминание с задачей завтра в 09:30 забрать заказ", true, true},
	} {
		t.Run(tc.text, func(t *testing.T) {
			a := testApp(t)
			store := new(fakeCommandStore)
			n := &commandNotifications{fakeNotifications: &fakeNotifications{}}
			a.Commands, a.Notifications = store, n
			h := a.NewMobileRouter()
			token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
			b, _ := json.Marshal(map[string]string{"text": tc.text})
			r := mobileRequest(h, "POST", "/mobile/v1/commands/preview", token, string(b))
			require.Equal(t, 200, r.Code)
			require.Contains(t, r.Body.String(), `"supports_create_task":true`)
			require.Equal(t, tc.text, store.text)
			require.Equal(t, "reminder", store.proposed.Kind)
			require.Equal(t, "забрать заказ", store.proposed.Title)
			require.Equal(t, &tc.proposed, store.proposed.CreateTask)
			require.Zero(t, n.calls)
			path := "/mobile/v1/commands/" + store.id + "/decision"
			require.Equal(t, 400, mobileRequest(h, "POST", path, token, `{"accept":true,"draft":{"kind":"task","date":"2099-01-08","title":"хлеб","create_task":true}}`).Code)
			d := store.proposed
			d.CreateTask = &tc.chosen
			b, _ = json.Marshal(map[string]any{"accept": true, "draft": d})
			for range 2 {
				require.Equal(t, 200, mobileRequest(h, "POST", path, token, string(b)).Code)
			}
			require.Equal(t, 1, n.calls)
			require.Equal(t, tc.chosen, n.task)
			require.Equal(t, &tc.chosen, store.final.CreateTask)
		})
	}
}
