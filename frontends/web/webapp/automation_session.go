package webapp

import (
	"net/http"
	"strings"
	"time"

	"notes-bot/frontends/web/views"
)

const (
	automationCookieName    = "notes_automations"
	automationSessionPrefix = "automations-"
	automationSessionTTL    = 30 * time.Minute
)

type automationSessionResponse struct {
	Session       string `json:"session"`
	MaxAgeSeconds int    `json:"max_age_seconds"`
}

// The mobile router authenticates the bearer and its revocation state before
// issuing this credential. The Web instance verifies it with the shared secret.
func (a *App) createAutomationSession(w http.ResponseWriter, r *http.Request) {
	if a.Workflows == nil {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	source, valid := a.parseSession(mobileToken(r))
	now := time.Now()
	expiry := now.Add(automationSessionTTL).Truncate(time.Second)
	if source.Expiry.Before(expiry) {
		expiry = source.Expiry
	}
	maxAge := int(expiry.Sub(now) / time.Second)
	if !valid || maxAge <= 0 {
		mobileError(w, http.StatusUnauthorized)
		return
	}
	mobileJSON(w, http.StatusOK, automationSessionResponse{
		Session:       a.signSession(automationSessionPrefix+newSessionID(), expiry),
		MaxAgeSeconds: maxAge,
	})
}

func (a *App) requireAutomationAuth(next http.Handler) http.Handler {
	regular := a.requireAuth(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(automationCookieName)
		if err != nil {
			regular.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if !verifyWebMutation(w, r) {
			return
		}
		tok, ok := a.parseSession(cookie.Value)
		if !ok || !strings.HasPrefix(tok.ID, automationSessionPrefix) || !a.activeSession(tok) || !cookieSecure(r) {
			http.Error(w, "automation session expired", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; form-action 'self'; object-src 'none'; frame-src 'none'; frame-ancestors 'none'")
		next.ServeHTTP(w, r.WithContext(views.EmbedAutomations(r.Context())))
	})
}
