package webapp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	pb "notes-bot/proto/automation/v1"
)

func TestMobileAutomationSessionOpensOnlyEmbeddedEditor(t *testing.T) {
	const path = "/mobile/v1/automations/session"
	mobile, web := testApp(t), testApp(t)
	client := &webWorkflowClient{workflow: &pb.Workflow{Id: 7, Revision: 2, Name: "Проверить покупки"}}
	mobile.Workflows, web.Workflows = client, client
	mobileHandler, webHandler := mobile.NewMobileRouter(), web.NewRouter()
	webSession := web.signSession(newSessionID(), time.Now().Add(time.Hour))
	ownerExpiry := time.Now().Add(10 * time.Minute).Truncate(time.Second)
	mobileSession := mobile.signSession(mobileSessionPrefix+newSessionID(), ownerExpiry)
	require.Equal(t, http.StatusUnauthorized, mobileRequest(mobileHandler, http.MethodPost, path, "", "{}").Code)
	require.Equal(t, http.StatusUnauthorized, mobileRequest(mobileHandler, http.MethodPost, path, webSession, "{}").Code)
	response := mobileRequest(mobileHandler, http.MethodPost, path, mobileSession, "{}")
	require.Equal(t, http.StatusOK, response.Code)
	require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	require.Empty(t, response.Result().Cookies())
	var scoped automationSessionResponse
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &scoped))
	require.NotEqual(t, mobileSession, scoped.Session)
	require.Positive(t, scoped.MaxAgeSeconds)
	token, valid := web.parseSession(scoped.Session)
	require.True(t, valid)
	require.Equal(t, ownerExpiry, token.Expiry)

	request := func(method, path, origin, cookieName, value string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "https://notes.invalid"+path, nil)
		if cookieName != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: value})
		}
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		webHandler.ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"/automations", "/automations/workflows/7"} {
		page := request(http.MethodGet, path, "", automationCookieName, scoped.Session)
		require.Equal(t, http.StatusOK, page.Code)
		require.Contains(t, page.Body.String(), `class="notes-app notes-embedded"`)
		require.NotContains(t, page.Body.String(), `class="notes-tabs"`)
		require.NotContains(t, page.Body.String(), `class="notes-toolbar"`)
		require.Contains(t, page.Header().Get("Content-Security-Policy"), "form-action 'self'")
		require.Empty(t, page.Result().Cookies())
	}
	page := request(http.MethodGet, "/automations", "", sessionCookieName, webSession)
	require.Equal(t, http.StatusOK, page.Code)
	require.Contains(t, page.Body.String(), `aria-label="Разделы Notes"`)
	require.Contains(t, page.Body.String(), `href="/automations" class="notes-tab"`)
	for _, name := range []string{automationCookieName, sessionCookieName} {
		require.Equal(t, http.StatusSeeOther, request(http.MethodGet, "/day", "", name, scoped.Session).Code)
	}
	require.Equal(t, http.StatusSeeOther, request(http.MethodGet, "/day", "", sessionCookieName, mobileSession).Code)
	require.Equal(t, http.StatusUnauthorized, request(http.MethodGet, "/automations", "", automationCookieName, mobileSession).Code)
	require.Equal(t, http.StatusForbidden, request(http.MethodPost, "/automations/workflows", "https://elsewhere.invalid", automationCookieName, scoped.Session).Code)
	expired := web.signSession(token.ID, time.Now().Add(-time.Minute))
	require.Equal(t, http.StatusUnauthorized, request(http.MethodGet, "/automations", "", automationCookieName, expired).Code)
	require.Equal(t, http.StatusUnauthorized, mobileRequest(mobileHandler, http.MethodPost, path, scoped.Session, "{}").Code)
	require.Equal(t, http.StatusOK, mobileRequest(mobileHandler, http.MethodDelete, "/mobile/v1/session", mobileSession, "").Code)
	require.Equal(t, http.StatusUnauthorized, mobileRequest(mobileHandler, http.MethodPost, path, mobileSession, "{}").Code)
}
