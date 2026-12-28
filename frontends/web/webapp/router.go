package webapp

import (
	"embed"
	"net/http"
	"time"

	"go.uber.org/zap"

	"notes-bot/internal/applog"
)

//go:embed static
var staticFS embed.FS

// NewRouter builds the full HTTP route table. Every route except /login and
// /static/* and the write-only finance webhook requires a session.
func (a *App) NewRouter() http.Handler {
	protected := http.NewServeMux()
	protected.HandleFunc("GET /{$}", a.handleIndex)
	protected.HandleFunc("GET /logout", a.handleLogout)

	a.registerDayRoutes(protected)
	a.registerEnglishRoutes(protected)
	a.registerCalendarRoutes(protected)
	a.registerReminderRoutes(protected)
	a.registerSearchRoutes(protected)
	a.registerAskRoutes(protected)
	a.registerBrowseRoutes(protected)
	a.registerSmartRoutes(protected)
	a.registerWebMarkdownRoutes(protected)
	protected.HandleFunc("GET /note/edit", a.handleNoteEdit)
	protected.HandleFunc("POST /note/edit", a.handleSaveNoteEdit)
	a.registerWebVoiceRoutes(protected)
	automationRoutes := http.NewServeMux()
	a.registerAutomationRoutes(automationRoutes)
	a.registerPlannerRoutes(automationRoutes)
	automations := a.requireAutomationAuth(automationRoutes)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /mini", a.handleMiniApp)
	mux.HandleFunc("POST /mini/session", a.handleTelegramLogin)
	mux.HandleFunc("GET /login", a.handleLoginPage)
	mux.HandleFunc("POST /login", a.handleLoginSubmit)
	mux.HandleFunc("GET /healthz", handleHealthz)
	mux.Handle("GET /static/", http.FileServerFS(staticFS))
	mux.Handle("/automations", automations)
	mux.Handle("/automations/", automations)
	a.registerFinance(mux, protected)
	mux.Handle("/", a.requireAuth(protected))

	return a.logRequests(mux)
}

func handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
}

func (a *App) handleIndex(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/day", http.StatusSeeOther)
}

func (a *App) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		writer := &responseWriter{ResponseWriter: w}
		next.ServeHTTP(writer, r)
		if writer.status == 0 {
			writer.status = http.StatusOK
		}
		if r.URL.Path == "/healthz" || IsStashRequest(r) || PrivateDiagnosticRoute(r) || IsPhotoMapRequest(r) {
			return
		}

		applog.With(r.Context(), a.Logger).Info("http request",
			zap.String("method", r.Method), zap.String("path", r.URL.Path), zap.Int("status", writer.status), zap.Duration("duration", time.Since(started)))
	})
}

type responseWriter struct {
	http.ResponseWriter
	status int
}

func (w *responseWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *responseWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}
