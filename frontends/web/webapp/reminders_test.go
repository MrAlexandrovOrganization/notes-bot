package webapp

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"time"

	"github.com/stretchr/testify/assert"

	"github.com/stretchr/testify/require"
	"notes-bot/internal/duration"

	"notes-bot/frontends/telegram/clients"
	"notes-bot/frontends/web/views"
	pb "notes-bot/proto/notifications"
)

func TestFormToScheduleParams_Daily(t *testing.T) {
	sp, err := formToScheduleParams(views.ReminderFormData{ScheduleType: "daily", Hour: 9, Minute: 30}, 3)
	require.NoError(t, err)
	assert.EqualValues(t, 9, sp.Hour)
	assert.EqualValues(t, 30, sp.Minute)
	assert.EqualValues(t, 3, sp.TzOffset)
	assert.Nil(t, sp.Extra)
}

func TestEditReminderFormAndUpdate(t *testing.T) {
	a := testApp(t)
	a.Cfg.RootID = 101
	reminders := &fakeNotifications{reminders: []*clients.ReminderInfo{{
		ID: 42, UserID: 101, Title: "Morning walk", ScheduleType: "daily", IsActive: true,
		ScheduleParams: &pb.ScheduleParams{Hour: 8, Minute: 15, TzOffset: 3},
	}}}
	a.Notifications = reminders
	router := a.NewRouter()
	cookie := &http.Cookie{Name: sessionCookieName, Value: a.signSession(newSessionID(), time.Now().Add(time.Hour))}
	request := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	page := request(http.MethodGet, "/reminders/42/edit", nil)
	require.Equal(t, http.StatusOK, page.Code)
	require.Contains(t, page.Body.String(), `value="Morning walk"`)
	require.Contains(t, page.Body.String(), `name="title" value=""`)
	require.Equal(t, 1, strings.Count(page.Body.String(), `name="title" value="Morning walk"`))
	require.Contains(t, page.Body.String(), `name="hour" min="0" max="23" value="8"`)
	require.Contains(t, page.Body.String(), `name="minute" min="0" max="59" value="15"`)
	// The existing reminder is unchecked, while the separate new form defaults to checked.
	require.Equal(t, 1, strings.Count(page.Body.String(), `name="create_task" checked`))
	require.Equal(t, 2, strings.Count(page.Body.String(), `name="create_task"`))

	newPage := request(http.MethodGet, "/reminders", nil)
	require.Equal(t, http.StatusOK, newPage.Code)
	require.Equal(t, 1, strings.Count(newPage.Body.String(), `name="create_task" checked`))
	invalid := request(http.MethodPost, "/reminders", url.Values{
		"title": {""}, "schedule_type": {"daily"}, "hour": {"8"}, "minute": {"15"},
	})
	require.NotContains(t, invalid.Body.String(), `name="create_task" checked`)

	saved := request(http.MethodPost, "/reminders/42", url.Values{
		"title": {"Doctor appointment"}, "schedule_type": {"once"}, "hour": {"10"}, "minute": {"45"},
		"date": {"2027-01-15"}, "create_task": {"on"},
	})
	require.Equal(t, http.StatusSeeOther, saved.Code)
	require.Equal(t, int64(42), reminders.updatedID)
	require.Equal(t, "Doctor appointment", reminders.updatedTitle)
	require.Equal(t, "once", reminders.updatedType)
	require.EqualValues(t, 10, reminders.updatedParams.Hour)
	require.EqualValues(t, 45, reminders.updatedParams.Minute)
	require.Equal(t, "2027-01-15", reminders.updatedParams.GetOnce().Date)
	require.True(t, reminders.updatedTask)
}

func TestFormToScheduleParams_Weekly(t *testing.T) {
	sp, err := formToScheduleParams(views.ReminderFormData{ScheduleType: "weekly", Hour: 9, Minute: 0, Days: []int{0, 4}}, 3)
	require.NoError(t, err)
	weekly := sp.GetWeekly()
	require.NotNil(t, weekly)
	assert.EqualValues(t, []int32{0, 4}, weekly.Days)
}

func TestFormToScheduleParams_WeeklyRequiresDays(t *testing.T) {
	_, err := formToScheduleParams(views.ReminderFormData{ScheduleType: "weekly", Hour: 9}, 3)
	assert.Error(t, err)
}

func TestFormToScheduleParams_WeeklyRejectsOutOfRangeDay(t *testing.T) {
	_, err := formToScheduleParams(views.ReminderFormData{ScheduleType: "weekly", Hour: 9, Days: []int{7}}, 3)
	assert.Error(t, err)
}

func TestFormToScheduleParams_Monthly(t *testing.T) {
	sp, err := formToScheduleParams(views.ReminderFormData{ScheduleType: "monthly", Hour: 10, DayOfMonth: 25}, 3)
	require.NoError(t, err)
	assert.EqualValues(t, 25, sp.GetMonthly().DayOfMonth)
}

func TestFormToScheduleParams_MonthlyRejectsOutOfRange(t *testing.T) {
	_, err := formToScheduleParams(views.ReminderFormData{ScheduleType: "monthly", Hour: 10, DayOfMonth: 32}, 3)
	assert.Error(t, err)
}

func TestFormToScheduleParams_Yearly(t *testing.T) {
	sp, err := formToScheduleParams(views.ReminderFormData{ScheduleType: "yearly", Hour: 20, Month: 6, Day: 2}, 3)
	require.NoError(t, err)
	assert.EqualValues(t, 6, sp.GetYearly().Month)
	assert.EqualValues(t, 2, sp.GetYearly().Day)
}

func TestFormToScheduleParams_Once(t *testing.T) {
	sp, err := formToScheduleParams(views.ReminderFormData{ScheduleType: "once", Hour: 8, Date: "2026-08-01"}, 3)
	require.NoError(t, err)
	assert.Equal(t, "2026-08-01", sp.GetOnce().Date)
}

func TestFormToScheduleParams_OnceRequiresDate(t *testing.T) {
	_, err := formToScheduleParams(views.ReminderFormData{ScheduleType: "once", Hour: 8}, 3)
	assert.Error(t, err)
}

func TestFormToScheduleParams_CustomDays(t *testing.T) {
	sp, err := formToScheduleParams(views.ReminderFormData{ScheduleType: "custom_days", Hour: 7, IntervalDays: 3}, 3)
	require.NoError(t, err)
	assert.EqualValues(t, 3, sp.GetCustomDays().IntervalDays)
}

func TestFormToScheduleParams_CustomDaysRejectsZero(t *testing.T) {
	_, err := formToScheduleParams(views.ReminderFormData{ScheduleType: "custom_days", Hour: 7, IntervalDays: 0}, 3)
	assert.Error(t, err)
}

func TestFormToScheduleParams_InvalidTime(t *testing.T) {
	_, err := formToScheduleParams(views.ReminderFormData{ScheduleType: "daily", Hour: 24, Minute: 0}, 3)
	assert.Error(t, err)
	_, err = formToScheduleParams(views.ReminderFormData{ScheduleType: "daily", Hour: -1, Minute: 0}, 3)
	assert.Error(t, err)
}

func TestFormToScheduleParams_UnknownType(t *testing.T) {
	_, err := formToScheduleParams(views.ReminderFormData{ScheduleType: "bogus", Hour: 9}, 3)
	assert.Error(t, err)
}

func TestParseDuration_BareMinutes(t *testing.T) {
	n, err := duration.Parse("90")
	require.NoError(t, err)
	assert.Equal(t, 90, n)
}

func TestParseDuration_CompositeUnits(t *testing.T) {
	cases := map[string]int{
		"30m":     30,
		"2h30m":   150,
		"1d12h":   2160,
		"1w":      10080,
		"1M":      43200,
		"3d6h30m": 3*1440 + 6*60 + 30,
	}
	for input, want := range cases {
		n, err := duration.Parse(input)
		require.NoError(t, err, input)
		assert.Equal(t, want, n, input)
	}
}

func TestParseDuration_RejectsOverflow(t *testing.T) {
	_, err := duration.Parse("90m")
	assert.Error(t, err)
	_, err = duration.Parse("27h")
	assert.Error(t, err)
	_, err = duration.Parse("8d")
	assert.Error(t, err)
}

func TestParseDuration_RejectsInvalid(t *testing.T) {
	_, err := duration.Parse("")
	assert.Error(t, err)
	_, err = duration.Parse("abc")
	assert.Error(t, err)
	_, err = duration.Parse("5x")
	assert.Error(t, err)
	_, err = duration.Parse("5m5m")
	assert.Error(t, err)
	_, err = duration.Parse("0")
	assert.Error(t, err)
	_, err = duration.Parse("-5")
	assert.Error(t, err)
}
