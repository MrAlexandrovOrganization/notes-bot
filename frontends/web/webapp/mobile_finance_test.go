package webapp

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"notes-bot/internal/financevault"
)

func TestFinanceVaultAPI(t *testing.T) {
	a := testApp(t)
	v, err := financevault.Open(t.TempDir(), t.TempDir())
	require.NoError(t, err)
	defer v.Close()
	a.FinanceVault = v
	router := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	const path = mobileFinancePath
	const inbox = path + "/events"
	for _, prefix := range []string{"", automationSessionPrefix, mapSessionPrefix} {
		invalid := a.signSession(prefix+newSessionID(), time.Now().Add(time.Hour))
		require.Equal(t, 401, mobileRequest(router, "GET", path, invalid, "").Code)
		require.Equal(t, 401, mobileRequest(router, "PUT", path, invalid, "{}").Code)
		require.Equal(t, 401, mobileRequest(router, "POST", inbox, invalid, "{}").Code)
	}
	require.True(t, PrivateDiagnosticRoute(httptest.NewRequest("GET", path, nil)))
	require.True(t, PrivateDiagnosticRoute(httptest.NewRequest("POST", inbox, nil)))
	require.Equal(t, 303, mobileRequest(a.NewRouter(), "GET", path, token, "").Code)
	initial := mobileRequest(router, "GET", path, token, "")
	require.Equal(t, "no-store", initial.Header().Get("Cache-Control"))
	require.JSONEq(t, `{"revision":0,"events":[],"ledger":null}`, initial.Body.String())

	const event = `{"id":"test:a","bank":"tbank","currency":"RUB","amount":-300000,"at":1700000000}`
	for range 2 {
		res := mobileRequest(router, "POST", inbox, token, event)
		require.Equal(t, 200, res.Code)
		require.JSONEq(t, `{"id":"test:a"}`, res.Body.String())
	}
	require.Equal(t, 409, mobileRequest(router, "POST", inbox, token, strings.Replace(event, "-300000", "1", 1)).Code)
	for _, bad := range []string{`{}`, event + event, strings.Replace(event, "-300000", "1.5", 1), strings.Replace(event, "tbank", "other", 1), strings.Replace(event, "RUB", "rub", 1), strings.Replace(event, "-300000", "0", 1), strings.Replace(event, "{", `{"body":"synthetic",`, 1), strings.Replace(event, "{", `{"at":1,`, 1)} {
		res := mobileRequest(router, "POST", inbox, token, bad)
		require.Equal(t, 400, res.Code)
		require.NotContains(t, res.Body.String(), "synthetic")
	}
	require.Equal(t, 413, mobileRequest(router, "POST", inbox, token, strings.Repeat("x", 1025)).Code)
	const ledger = `{"version":1,"accounts":[],"entries":[],"checks":[],"rates":{},"ignored":[],"links":[],"imports":[],"evidence":{}}`
	const update = `{"revision":0,"ledger":` + ledger + `}`
	for _, bad := range []string{`{"ledger":` + ledger + `}`, `{"revision":0,"ledger":{}}`, strings.Replace(update, "1", "2", 1), strings.Replace(update, "[]", "null", 1), strings.Replace(update, "{", `{"revision":0,`, 1)} {
		require.Equal(t, 400, mobileRequest(router, "PUT", path, token, bad).Code)
	}
	const want = `{"revision":1,"ledger":` + ledger + `,"events":[` + event + `]}`
	require.JSONEq(t, want, mobileRequest(router, "PUT", path, token, update).Body.String())
	require.Equal(t, 409, mobileRequest(router, "PUT", path, token, update).Code)
	require.JSONEq(t, want, mobileRequest(router, "GET", path, token, "").Body.String())
	require.Equal(t, 200, mobileRequest(router, "DELETE", "/mobile/v1/session", token, "").Code)
	require.Equal(t, 401, mobileRequest(router, "GET", path, token, "").Code)
}
