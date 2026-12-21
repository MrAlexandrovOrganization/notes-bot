package webapp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"notes-bot/frontends/telegram/clients"
	notificationspb "notes-bot/proto/notifications"
)

type mobileCore struct {
	*fakeCore
	seen    map[string]string
	appends int
}

func (f *mobileCore) AppendToNoteOnce(_ context.Context, date, text, id string) (bool, error) {
	return f.appendOnce(date, text, id)
}
func (f *mobileCore) AppendToNoteByPathOnce(_ context.Context, path, text, id string) (bool, error) {
	return f.appendOnce(path, text, id)
}
func (f *mobileCore) AddTaskOnce(_ context.Context, date, text, id, taskID string) (bool, error) {
	if taskID != "" {
		text += "\x00" + taskID
	}
	return f.appendOnce("task:"+date, text, id)
}
func (f *mobileCore) DeleteTask(_ context.Context, date string, index int, text, id, hash string) (bool, error) {
	if date != "08-Dec-2026" || index != 2 || text != "Задача" || id != "identity" || hash != "hash" {
		return false, status.Error(codes.FailedPrecondition, "changed")
	}
	return true, nil
}
func (f *mobileCore) appendOnce(target, text, id string) (bool, error) {
	value := target + "\x00" + text
	if previous, ok := f.seen[id]; ok {
		if previous != value {
			return false, status.Error(codes.AlreadyExists, "private content must not escape")
		}
		return true, nil
	}
	f.seen[id] = value
	f.appends++
	return true, nil
}

func mobileRequest(handler http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func TestMobileAuthIsolationAndLogout(t *testing.T) {
	a := testApp(t)
	a.Core = newFakeCore()
	h := a.NewMobileRouter()
	require.Equal(t, 401, mobileRequest(h, "GET", "/mobile/v1/bootstrap", "", "").Code)
	require.Equal(t, 401, mobileRequest(h, "POST", "/mobile/v1/session", "", `{"password":"wrong"}`).Code)
	login := mobileRequest(h, "POST", "/mobile/v1/session", "", `{"password":"s3cret"}`)
	require.Equal(t, 200, login.Code)
	var response map[string]string
	require.NoError(t, json.Unmarshal(login.Body.Bytes(), &response))
	token := response["token"]
	require.NotEmpty(t, token)
	require.Equal(t, 200, mobileRequest(h, "GET", "/mobile/v1/bootstrap", token, "").Code)
	webToken := a.signSession(newSessionID(), time.Now().Add(time.Hour))
	require.Equal(t, 401, mobileRequest(h, "GET", "/mobile/v1/bootstrap", webToken, "").Code)
	require.Equal(t, 200, mobileRequest(h, "DELETE", "/mobile/v1/session", token, "").Code)
	require.Equal(t, 401, mobileRequest(h, "GET", "/mobile/v1/bootstrap", token, "").Code)
	// Public web never exposes native login, including when an authenticated
	// browser guesses its URL.
	r := httptest.NewRequest("POST", "/mobile/v1/session", bytes.NewBufferString(`{"password":"s3cret"}`))
	r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: webToken})
	w := httptest.NewRecorder()
	a.NewRouter().ServeHTTP(w, r)
	require.Equal(t, 404, w.Code)
}

func TestMobileUpdateReminderUsesTypedScheduleAndReturnsEditableDetails(t *testing.T) {
	a := testApp(t)
	a.Cfg.RootID = 101
	reminder := &clients.ReminderInfo{ID: 42, UserID: 101, Title: "Morning", ScheduleType: "daily", IsActive: true,
		ScheduleParams: &notificationspb.ScheduleParams{Hour: 8, Minute: 10, TzOffset: 3}}
	service := &fakeNotifications{reminders: []*clients.ReminderInfo{reminder}, created: reminder}
	a.Notifications = service
	token := a.signSession("android-"+newSessionID(), time.Now().Add(time.Hour))
	h := a.NewMobileRouter()
	updated := mobileRequest(h, "PUT", "/mobile/v1/reminders/42", token,
		`{"Title":"Dentist","ScheduleType":"once","Hour":10,"Minute":45,"Date":"2027-01-15","CreateTask":true}`)
	require.Equal(t, 200, updated.Code)
	require.Equal(t, int64(42), service.updatedID)
	require.Equal(t, "Dentist", service.updatedTitle)
	require.Equal(t, "once", service.updatedType)
	require.EqualValues(t, 10, service.updatedParams.Hour)
	require.Equal(t, "2027-01-15", service.updatedParams.GetOnce().Date)
	require.True(t, service.updatedTask)

	listed := mobileRequest(h, "GET", "/mobile/v1/reminders", token, "")
	require.Equal(t, 200, listed.Code)
	require.Contains(t, listed.Body.String(), `"Hour":8`)
	require.Contains(t, listed.Body.String(), `"Minute":10`)
}

func TestMobileOfflineReminders(t *testing.T) {
	a := testApp(t)
	a.Cfg.RootID = 101
	a.Cfg.TimezoneOffsetHours = 3
	const id = "515a14ac-5cba-4b4c-a540-71cd0cd12345"
	const base = "/mobile/v1/reminders"
	reminder := &clients.ReminderInfo{ID: 42, RequestID: id, UserID: 101, Title: "Вода", ScheduleType: "custom_days", IsActive: true,
		ScheduleParams: &notificationspb.ScheduleParams{Hour: 8, Minute: 10, TzOffset: 3,
			Extra: &notificationspb.ScheduleParams_CustomDays{CustomDays: &notificationspb.ScheduleParams_CustomDaysExtra{IntervalDays: 3}}}}
	service := &fakeNotifications{reminders: []*clients.ReminderInfo{reminder}, created: reminder}
	a.Notifications = service
	token := a.signSession("android-"+newSessionID(), time.Now().Add(time.Hour))
	handler := a.NewMobileRouter()
	post := func(suffix, body string) *httptest.ResponseRecorder {
		return mobileRequest(handler, "POST", base+suffix, token, body)
	}
	const form = `{"client_id":"` + id + `","Title":"Вода","ScheduleType":"custom_days","Hour":8,"Minute":10,"IntervalDays":3,"first_fire_at":"2027-01-05T05:10:00Z"}`
	for _, invalid := range []string{`null`, `""`, `"bad"`, `"00000000-0000-0000-0000-000000000000"`} {
		require.Equal(t, 400, post("", strings.Replace(form, `"`+id+`"`, invalid, 1)).Code)
	}
	require.Nil(t, service.createdOnce)
	require.Equal(t, 200, post("", `{"Title":"Legacy","ScheduleType":"daily","Hour":9}`).Code)
	require.Nil(t, service.createdOnce)
	created := post("", form)
	require.Equal(t, 200, created.Code)
	require.Equal(t, id, service.createdOnce.GetRequestId())
	require.EqualValues(t, 101, service.createdOnce.GetReminder().GetUserId())
	require.EqualValues(t, 3, service.createdOnce.GetReminder().GetScheduleParams().GetCustomDays().GetIntervalDays())
	require.Equal(t, "2027-01-05T05:10:00Z", service.createdOnce.FirstFireAt.AsTime().Format(time.RFC3339))
	var out struct{ Reminder map[string]any }
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &out))
	require.Equal(t, id, out.Reminder["client_id"])
	require.EqualValues(t, 8, out.Reminder["Hour"])
	require.EqualValues(t, 3, out.Reminder["IntervalDays"])
	listed := mobileRequest(handler, "GET", base, token, "")
	var list struct{ Reminders []map[string]any }
	require.NoError(t, json.Unmarshal(listed.Body.Bytes(), &list))
	require.Equal(t, []map[string]any{out.Reminder}, list.Reminders)
	service.createErr = status.Error(codes.AlreadyExists, "private data")
	conflict := post("", form)
	require.Equal(t, 409, conflict.Code)
	require.NotContains(t, conflict.Body.String(), "private data")
	service.createErr = status.Error(codes.Unimplemented, "old server")
	require.Equal(t, 503, post("", form).Code)
	service.createErr = nil
	const action = `{"action":"postpone","id":42,"postpone_until":"2027-01-05T05:40:00Z","expected_fire_at":"2027-01-05T05:10:00Z"}`
	require.Equal(t, 400, post("/action", strings.Replace(action, `"id":42`, `"id":42,"minutes":30`, 1)).Code)
	require.Equal(t, 200, post("/action", action).Code)
	require.Equal(t, "2027-01-05T05:40:00Z", service.postponedUntil.PostponeUntil.AsTime().Format(time.RFC3339))
	require.Equal(t, "2027-01-05T05:10:00Z", service.postponedUntil.ExpectedFireAt.AsTime().Format(time.RFC3339))
	require.Zero(t, service.postponedMins)
	require.Equal(t, 200, post("/action", `{"action":"postpone","id":42,"minutes":30}`).Code)
	require.EqualValues(t, 30, service.postponedMins)
}

func TestMobileAppendRetryAndConflict(t *testing.T) {
	a := testApp(t)
	core := &mobileCore{fakeCore: newFakeCore(), seen: map[string]string{}}
	a.Core = core
	token := a.signSession("android-"+newSessionID(), time.Now().Add(time.Hour))
	h := a.NewMobileRouter()
	const id = "515a14ac-5cba-4b4c-a540-71cd0cd12345"
	body := `{"id":"` + id + `","date":"05-Nov-2026","path":"","text":"Текст & <заметка>"}`
	// Simulate lost response: submit exactly the same persisted payload twice.
	for range 2 {
		w := mobileRequest(h, "POST", "/mobile/v1/append", token, body)
		require.Equal(t, 200, w.Code)
		require.JSONEq(t, `{"id":"`+id+`","stored":true}`, w.Body.String())
	}
	require.Equal(t, 1, core.appends)
	w := mobileRequest(h, "POST", "/mobile/v1/append", token, strings.Replace(body, "Текст", "Changed", 1))
	require.Equal(t, 409, w.Code)
	require.NotContains(t, w.Body.String(), "private content")
	for _, invalid := range []string{`{}`, strings.Replace(body, id, "bad", 1), strings.Replace(body, `"path":""`, `"path":"other.md"`, 1), body + `{}`, strings.Replace(body, `"text":`, `"unknown":1,"text":`, 1), `{"text":"` + strings.Repeat("x", 300000) + `"}`} {
		require.Equal(t, 400, mobileRequest(h, "POST", "/mobile/v1/append", token, invalid).Code)
	}
	require.Equal(t, 1, core.appends)
}

func TestMobileAppendFailsClosedWithoutIdempotentCore(t *testing.T) {
	a := testApp(t)
	a.Core = newFakeCore()
	token := a.signSession("android-"+newSessionID(), time.Now().Add(time.Hour))
	w := mobileRequest(a.NewMobileRouter(), "POST", "/mobile/v1/append", token, `{"id":"515a14ac-5cba-4b4c-a540-71cd0cd12345","date":"05-Nov-2026","text":"keep me"}`)
	require.Equal(t, 503, w.Code)
}

func TestMobileAddTaskRetryAndValidation(t *testing.T) {
	a := testApp(t)
	core := &mobileCore{fakeCore: newFakeCore(), seen: map[string]string{}}
	a.Core = core
	token := a.signSession("android-"+newSessionID(), time.Now().Add(time.Hour))
	h := a.NewMobileRouter()
	const body = `{"id":"515a14ac-5cba-4b4c-a540-71cd0cd12345","date":"08-Dec-2026","text":"Задача"}`
	for range 2 {
		w := mobileRequest(h, "POST", "/mobile/v1/task/add", token, body)
		require.Equal(t, 200, w.Code)
	}
	require.Equal(t, 1, core.appends)
	require.Equal(t, "task:08-Dec-2026\x00Задача", core.seen["mobile-task:515a14ac-5cba-4b4c-a540-71cd0cd12345"])
	require.Equal(t, 409, mobileRequest(h, "POST", "/mobile/v1/task/add", token, strings.Replace(body, "Задача", "Другая", 1)).Code)
	require.Equal(t, 400, mobileRequest(h, "POST", "/mobile/v1/task/add", token, strings.Replace(body, "Задача", " ", 1)).Code)
	a.Core = newFakeCore()
	require.Equal(t, 503, mobileRequest(a.NewMobileRouter(), "POST", "/mobile/v1/task/add", token, body).Code)
}

func TestMobileAddTaskWithPermanentID(t *testing.T) {
	a := testApp(t)
	core := &mobileCore{fakeCore: newFakeCore(), seen: map[string]string{}}
	a.Core = core
	token := a.signSession("android-"+newSessionID(), time.Now().Add(time.Hour))
	h := a.NewMobileRouter()
	const id = "515a14ac-5cba-4b4c-a540-71cd0cd12345"
	const body = `{"id":"` + id + `","date":"08-Dec-2026","text":"Задача","task_id":"` + id + `"}`
	post := func(body string) *httptest.ResponseRecorder {
		return mobileRequest(h, "POST", "/mobile/v1/task/add", token, body)
	}
	for range 2 {
		w := post(body)
		require.Equal(t, 200, w.Code)
		require.JSONEq(t, `{"id":"`+id+`","stored":true,"task_id":"`+id+`"}`, w.Body.String())
	}
	require.Equal(t, "task:08-Dec-2026\x00Задача\x00"+id, core.seen["mobile-task:"+id])
	for _, invalid := range []string{`null`, `""`, `"bad"`, `"00000000-0000-0000-0000-000000000000"`, `"` + strings.ToUpper(id) + `"`} {
		require.Equal(t, 400, post(strings.Replace(body, `"task_id":"`+id+`"`, `"task_id":`+invalid, 1)).Code)
	}
	require.Equal(t, 409, post(strings.Replace(body, `"task_id":"5`, `"task_id":"7`, 1)).Code)
	require.Equal(t, 1, core.appends)
}

func TestMobileDeleteTask(t *testing.T) {
	a := testApp(t)
	a.Core = &mobileCore{fakeCore: newFakeCore(), seen: map[string]string{}}
	token := a.signSession("android-"+newSessionID(), time.Now().Add(time.Hour))
	h := a.NewMobileRouter()
	const body = `{"date":"08-Dec-2026","index":2,"text":"Задача","id":"identity","content_hash":"hash"}`
	require.Equal(t, 200, mobileRequest(h, "POST", "/mobile/v1/task/delete", token, body).Code)
	require.Equal(t, 409, mobileRequest(h, "POST", "/mobile/v1/task/delete", token, strings.Replace(body, "Задача", "changed", 1)).Code)
	require.Equal(t, 400, mobileRequest(h, "POST", "/mobile/v1/task/delete", token, strings.Replace(body, `"index":2`, `"index":-1`, 1)).Code)
	require.Equal(t, 401, mobileRequest(h, "POST", "/mobile/v1/task/delete", "", body).Code)
}

func TestMobileLoginRateLimitAndCrossOrigin(t *testing.T) {
	a := testApp(t)
	h := a.NewMobileRouter()
	for range loginMaxFailures {
		require.Equal(t, 401, mobileRequest(h, "POST", "/mobile/v1/session", "", `{"password":"bad"}`).Code)
	}
	require.Equal(t, 429, mobileRequest(h, "POST", "/mobile/v1/session", "", `{"password":"s3cret"}`).Code)
	r := httptest.NewRequest("POST", "/mobile/v1/append", nil)
	r.Header.Set("Origin", "https://untrusted.example")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	require.Equal(t, 403, w.Code)
}

func TestMobileTaskRejectsStaleText(t *testing.T) {
	a := testApp(t)
	a.Core = newFakeCore()
	token := a.signSession("android-"+newSessionID(), time.Now().Add(time.Hour))
	w := mobileRequest(a.NewMobileRouter(), "POST", "/mobile/v1/task", token, `{"date":"05-Nov-2026","index":0,"state":2,"text":"old task"}`)
	require.Equal(t, 409, w.Code)
}
