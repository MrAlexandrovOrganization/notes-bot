package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.uber.org/zap"

	"notes-bot/frontends/telegram/clients"
	"notes-bot/frontends/web/config"
	"notes-bot/frontends/web/webapp"
	"notes-bot/internal/applog"
	"notes-bot/internal/commandstore"
	"notes-bot/internal/diaryreview"
	"notes-bot/internal/finance"
	"notes-bot/internal/financevault"
	"notes-bot/internal/galleryreview"
	"notes-bot/internal/grpcutil"
	"notes-bot/internal/health"
	"notes-bot/internal/learning"
	"notes-bot/internal/pomodoro"
	"notes-bot/internal/stash"
	"notes-bot/internal/telemetry"
	automationpb "notes-bot/proto/automation/v1"
	englishpb "notes-bot/proto/english/v1"
	geopb "notes-bot/proto/georeminders/v1"
)

func main() {
	if healthCommand(os.Args) {
		return
	}
	logger := applog.New("notes-bot-web",
		os.Getenv("WEB_PASSWORD"),
		os.Getenv("WEB_SESSION_SECRET"),
		os.Getenv("NOTES_GALLERY_TOKEN"),
		os.Getenv("BOT_TOKEN"),
	)

	cfg, err := config.Load()
	if err != nil {
		logger.Fatal("failed to load config", zap.Error(err))
	}
	if err := cfg.Validate(); err != nil {
		logger.Fatal("invalid config", zap.Error(err))
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if len(os.Args) >= 2 && os.Args[1] == "diary-metadata" {
		if err := diaryMetadataCommand(ctx, cfg.CoreGRPCHost, cfg.CoreGRPCPort, os.Args[2:]); err != nil {
			logger.Fatal("diary metadata operation stopped; verify revisions and planned batch")
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "migrate-learning" {
		dbCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		pool, err := openDatabase(dbCtx)
		if err != nil {
			logger.Fatal("cannot connect for learning migration")
		}
		defer pool.Close()
		if err := learning.New(pool, cfg.RootID).Migrate(dbCtx); err != nil {
			logger.Fatal("learning migration failed")
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "migrate-pomodoro" {
		dbCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		pool, err := openDatabase(dbCtx)
		if err != nil {
			logger.Fatal("cannot connect for Pomodoro migration")
		}
		defer pool.Close()
		store := pomodoro.Store{Pool: pool}
		if err := store.Migrate(dbCtx); err != nil {
			logger.Fatal("Pomodoro migration failed")
		}
		commands := &commandstore.Store{Pool: pool}
		if err := commands.Migrate(dbCtx); err != nil {
			logger.Fatal("command migration failed")
		}
		if err := diaryreview.New(pool).Migrate(dbCtx); err != nil {
			logger.Fatal("diary review migration failed")
		}
		return
	}

	shutdown, err := telemetry.InitTracer(ctx, "web")
	if err != nil {
		logger.Fatal("failed to init tracer", zap.Error(err))
	}
	defer shutdown(context.Background()) //nolint:errcheck

	metricsHandler, metricsShutdown, err := telemetry.InitMetrics()
	if err != nil {
		logger.Fatal("failed to init metrics", zap.Error(err))
	}
	defer metricsShutdown()

	metricsPort := os.Getenv("METRICS_PORT")
	if metricsPort == "" {
		metricsPort = "9105"
	}
	grpcutil.StartMetricsServer(logger, metricsPort, metricsHandler)

	coreClient, err := clients.NewCoreClient(cfg.CoreGRPCHost, cfg.CoreGRPCPort)
	if err != nil {
		logger.Fatal("failed to create core client", zap.Error(err))
	}
	defer coreClient.Close()

	notifClient, err := clients.NewNotificationsClient(cfg.NotificationsGRPCHost, cfg.NotificationsGRPCPort)
	if err != nil {
		logger.Fatal("failed to create notifications client", zap.Error(err))
	}
	defer notifClient.Close()

	searchClient, err := clients.NewSearchClient(cfg.SearchGRPCHost, cfg.SearchGRPCPort)
	if err != nil {
		logger.Fatal("failed to create search client", zap.Error(err))
	}
	defer searchClient.Close()

	llmClient := clients.NewLLMClient(cfg.LLMHost, cfg.LLMPort, cfg.LLMModel)

	app := &webapp.App{
		Cfg:           cfg,
		Core:          coreClient,
		Notifications: notifClient,
		Calendar:      notifClient.Calendar(),
		Search:        searchClient,
		LLM:           llmClient,
		Logger:        logger,
	}

	automationsEnabled := os.Getenv("AUTOMATIONS_ENABLED") == "true"
	if automationsEnabled || cfg.MobileOnly {
		conn, err := grpcutil.Dial(cfg.NotificationsGRPCHost, cfg.NotificationsGRPCPort)
		if err != nil {
			logger.Fatal("failed to create notifications features client", zap.Error(err))
		}
		defer conn.Close()
		if automationsEnabled {
			app.Automations = automationpb.NewAutomationsServiceClient(conn)
			app.Workflows = automationpb.NewWorkflowsServiceClient(conn)
		}
		app.GeoReminders = geopb.NewGeoRemindersServiceClient(conn)
	}
	englishConn, err := grpcutil.Dial(cfg.EnglishGRPCHost, cfg.EnglishGRPCPort)
	if err != nil {
		logger.Fatal("failed to create English client", zap.Error(err))
	}
	defer englishConn.Close()
	app.English = englishpb.NewEnglishServiceClient(englishConn)

	var router http.Handler
	var voiceDone <-chan struct{}
	readTimeout := 15 * time.Second
	if cfg.MobileOnly || os.Getenv("WEB_VOICE_ENABLED") == "true" {
		var closeVoice func()
		closeVoice, voiceDone, err = startVoice(ctx, app, coreClient, cfg.MobileOnly)
		if err != nil {
			logger.Fatal("failed to start voice worker", zap.Error(err))
		}
		defer closeVoice()
		readTimeout = 2 * time.Minute
	}
	if cfg.MobileOnly {
		app.FinanceVault, err = financevault.Open("/var/lib/notes-ledger", "/var/lib/notes-ledger-key")
		if err != nil {
			logger.Fatal("finance ledger or key unavailable")
		}
		defer app.FinanceVault.Close()
		app.Stash, err = stash.New(os.Getenv("NOTES_STASH_URL"))
		if err != nil {
			logger.Fatal("invalid mobile stash configuration")
		}
		if password, enabled := os.LookupEnv("NOTES_HEALTH_APPLE_PASSWORD"); enabled {
			store, err := health.Open(ctx, health.ComposeDatabase, "apple", password)
			if err != nil {
				logger.Fatal("health database configuration or schema unavailable")
			}
			defer store.Close()
			app.Health = store
		}
		app.Gallery, err = galleryreview.New(os.Getenv("NOTES_GALLERY_ADDR"), os.Getenv("NOTES_GALLERY_HOST"), os.Getenv("NOTES_GALLERY_TOKEN"))
		if err != nil {
			logger.Fatal("invalid mobile gallery configuration")
		}
		peopleCtx, stopPeople := context.WithCancel(ctx)
		peopleDone := make(chan struct{})
		go func() {
			defer close(peopleDone)
			app.RunPeople(peopleCtx)
		}()
		defer func() { stopPeople(); <-peopleDone }()
		go app.RunPhotoMap(ctx)
		router = app.NewMobileRouter()
	} else {
		app.Finance = finance.New("/var/lib/notes-finance")
		router = app.NewRouter()
	}
	srv := &http.Server{
		Addr: cfg.WebListenAddr,
		Handler: otelhttp.NewHandler(router, "web", otelhttp.WithFilter(func(r *http.Request) bool {
			return r.URL.Path != webapp.PlaceTilePath && !webapp.IsStashRequest(r) && !webapp.PrivateDiagnosticRoute(r) && !webapp.IsPhotoMapRequest(r)
		})),
		ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout:       readTimeout,
		WriteTimeout:      5 * time.Minute,
	}

	go func() {
		logger.Info("web frontend started", zap.String("addr", cfg.WebListenAddr))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Fatal("http server error", zap.Error(err))
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down web frontend")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Warn("http server shutdown error", zap.Error(err))
	}
	if voiceDone != nil {
		select {
		case <-voiceDone:
		case <-shutdownCtx.Done():
			logger.Warn("voice worker shutdown timed out")
		}
	}
}
