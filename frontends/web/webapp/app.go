// Package webapp implements the web frontend's HTTP handlers on top of the
// same gRPC/HTTP clients used by the Telegram frontend (notes-bot/frontends/telegram/clients).
package webapp

import (
	"sync"
	"time"

	"go.uber.org/zap"

	"notes-bot/frontends/telegram/clients"
	"notes-bot/frontends/web/config"
	"notes-bot/internal/finance"
	"notes-bot/internal/financevault"
	"notes-bot/internal/galleryreview"
	"notes-bot/internal/learning"
	"notes-bot/internal/stash"
	apb "notes-bot/proto/automation/v1"
	englishpb "notes-bot/proto/english/v1"
	geopb "notes-bot/proto/georeminders/v1"
)

// App holds shared dependencies for all HTTP handlers.
type App struct {
	diagnostics    diagnosticStore
	photoMap       photoMapCache
	Stash          *stash.Client
	Gallery        *galleryreview.Client
	Learning       *learning.Store
	learningImport sync.Mutex
	Review         diaryReviewStore
	Health         appleHealthStore
	Calendar       calendarClient
	Finance        *finance.Store
	FinanceVault   *financevault.Vault
	financeGate    sync.Mutex
	CommandModel   *clients.LLMClient
	Automations    apb.AutomationsServiceClient
	Workflows      apb.WorkflowsServiceClient
	GeoReminders   geopb.GeoRemindersServiceClient
	English        englishpb.EnglishServiceClient
	Cfg            *config.Config
	Core           clients.CoreService
	Notifications  clients.NotificationsService
	Search         clients.SearchService
	LLM            clients.LLMService
	Voice          mobileVoiceStore
	Commands       commandStore
	CommandWhisper commandWhisper
	Pomodoro       pomodoroStore
	Logger         *zap.Logger

	// Bound concurrent directory refreshes after a Gallery restart.
	galleryDirectoryMu sync.Mutex

	// revokedSessions tracks logged-out session IDs until their natural
	// expiry, so a stolen cookie cannot outlive a logout.
	sessionsMu      sync.Mutex
	revokedSessions map[string]time.Time

	// loginAttempts bounds password guessing: remote IP -> attempt timestamps.
	loginMu        sync.Mutex
	loginFailures  map[string][]time.Time
	telegramLogins map[string]time.Time
}
