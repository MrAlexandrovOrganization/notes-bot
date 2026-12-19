package webapp

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"notes-bot/internal/finance"
)

func TestFinanceShortcutToReview(t *testing.T) {
	a := testApp(t)
	a.Finance = finance.New(t.TempDir())
	h := a.NewRouter()
	key, err := a.Finance.Token()
	require.NoError(t, err)
	send := func(method, path, data string, login bool, bearer string, code int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(data))
		if login {
			r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: a.signSession(newSessionID(), time.Now().Add(time.Hour))})
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		require.Equal(t, code, w.Code)
		return w.Body.String()
	}
	const endpoint = "/finance/events"
	const payload = `{"source":"Ozon","body":"Покупка 123,45 ₽ <script>bad</script>"}`
	send("GET", "/finance", "", false, key, 303)
	send("POST", endpoint, payload, true, "", 401)
	send("POST", endpoint, payload, false, strings.Repeat("a", 64), 401)
	send("POST", endpoint, payload+"{}", false, key, 400)
	send("POST", endpoint, `{"source":"Ozon","body":"Ваш код 1234"}`, false, key, 204)
	for range 2 {
		send("POST", endpoint, payload, false, key, 202)
	}
	events, err := a.Finance.List()
	require.NoError(t, err)
	require.Len(t, events, 1)
	id := events[0].ID
	page := func() string { return send("GET", "/finance", "", true, "", 200) }
	require.Contains(t, page(), key)
	require.NotContains(t, page(), "<script>bad")
	require.Contains(t, page(), `class="finance-total">0 ₽`)
	require.True(t, strings.HasPrefix(send("GET", "/finance/shortcut", "", true, "", 200), "AEA1"))
	label := func(kind, amount string, status int) {
		send("POST", "/finance/label", url.Values{"id": {id}, "kind": {kind}, "amount": {amount}}.Encode(), true, "", status)
	}
	label("expense", "123.456", 400)
	label("expense", "123,45", 303)
	require.Contains(t, page(), `class="finance-total">123,45 ₽`)
	label("transfer", "123.45", 303)
	require.Contains(t, page(), `class="finance-total">0 ₽`)
	send("POST", "/finance/rotate", "", true, "", 303)
	send("POST", endpoint, payload, false, key, 401)
	send("POST", "/finance/delete", "id="+id, true, "", 303)
	require.NotContains(t, page(), "Покупка")
}
