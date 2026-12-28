package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
	"go.uber.org/zap"

	"notes-bot/internal/applog"
	"notes-bot/internal/automationevents"
	"notes-bot/internal/automations"
	"notes-bot/internal/env"
	"notes-bot/internal/georeminders"
	"notes-bot/internal/grpcutil"
	"notes-bot/internal/taskactions"
	"notes-bot/internal/telemetry"
	"notes-bot/notifications"
	apb "notes-bot/proto/automation/v1"
	geopb "notes-bot/proto/georeminders/v1"
	notespb "notes-bot/proto/notes"
	pb "notes-bot/proto/notifications"
)

var logger *zap.Logger

func init() {
	logger = applog.New("notes-bot-notifications")
}

// Without APNs the original Telegram consumer owns the outbox unless
// explicitly disabled. In that case Kafka owns it for the mobile feed alone.
func configureGeoDelivery(server *georeminders.Server, push bool) {
	server.TelegramDelivery = env.Bool("GEO_TELEGRAM_ENABLED", !push)
	server.KafkaDelivery = push || !server.TelegramDelivery
	server.PushEnabled = push
}

func main() {
	notifications.SetLogger(logger)

	cfg := notifications.LoadConfig()
	if err := cfg.Validate(); err != nil {
		logger.Fatal("invalid config", zap.Error(err))
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	shutdown, err := telemetry.InitTracer(ctx, "notifications")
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
		metricsPort = "9101"
	}
	grpcutil.StartMetricsServer(logger, metricsPort, metricsHandler)

	pool, err := notifications.NewPool(ctx, cfg.DSN())
	if err != nil {
		logger.Fatal("failed to connect to postgres", zap.Error(err))
	}
	defer pool.Close()
	if len(os.Args) > 1 && os.Args[1] == "migrate-reminder-schedules" {
		migrationCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if err := notifications.MigrateReminderSchedules(migrationCtx, pool); err != nil {
			logger.Fatal("reminder schedules migration failed")
		}
		return
	}
	autoEnabled, err := automationevents.Enabled()
	if err != nil {
		logger.Fatal("invalid automations configuration")
	}
	actionDay := taskactions.Day{TimezoneOffsetHours: cfg.TimezoneOffsetHours, StartHour: cfg.DayStartHour}
	autoStore := &automations.Store{Pool: pool, Day: actionDay}
	if len(os.Args) > 1 && os.Args[1] == "migrate-automations" {
		migrationCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if err := autoStore.Migrate(migrationCtx); err != nil {
			logger.Fatal("automation migration failed")
		}
		return
	}

	geoConfig, err := georeminders.LoadConfig()
	if err != nil {
		logger.Fatal("invalid geofence configuration")
	}
	geoStore := &georeminders.Store{Pool: pool, Day: actionDay}
	if len(os.Args) > 1 && os.Args[1] == "migrate-geo" {
		migrationCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if err := geoStore.Migrate(migrationCtx); err != nil {
			logger.Fatal("geofence migration failed")
		}
		return
	}

	enableAPNS := env.Bool("GEO_KAFKA_ENABLED", false)
	var apns *georeminders.APNS
	if enableAPNS {
		if geoConfig.Address == "" || cfg.KafkaBootstrapServers == "" {
			logger.Fatal("geofence Kafka delivery requires Location and a Kafka broker")
		}
		apns, err = georeminders.NewAPNSFromEnv()
		if err != nil {
			logger.Fatal("invalid APNs configuration")
		}
		if apns == nil {
			logger.Fatal("geofence Kafka delivery requires APNs configuration")
		}
	}

	if err := notifications.CheckReminderSchedules(ctx, pool); err != nil {
		logger.Fatal("reminder schedules schema unavailable; run make migrate-reminder-schedules")
	}

	// Active reminders gauge — queried from DB on each Prometheus scrape.
	meter := otel.GetMeterProvider().Meter("notifications")
	_, err = meter.Int64ObservableGauge("notifications.active.reminders",
		metric.WithDescription("Number of active reminders"),
		metric.WithInt64Callback(func(ctx context.Context, o metric.Int64Observer) error {
			count, err := notifications.CountActiveReminders(ctx, pool)
			if err != nil {
				return err
			}
			o.Observe(count)
			return nil
		}),
	)
	if err != nil {
		logger.Warn("failed to register active reminders gauge", zap.Error(err))
	}

	scheduler := notifications.NewScheduler(ctx, pool, cfg)
	schedulerDone := make(chan struct{})
	go func() {
		defer close(schedulerDone)
		scheduler.Run(ctx)
	}()

	lis, err := net.Listen("tcp", fmt.Sprintf(":%s", cfg.GRPCPort))
	if err != nil {
		logger.Fatal("failed to listen", zap.Error(err))
	}

	grpcServer := grpcutil.NewServer(logger)
	calendarOwner, _ := strconv.ParseInt(os.Getenv("ROOT_ID"), 10, 64)
	cfg.CalendarOwner = calendarOwner
	reminderServer := notifications.NewNotificationsServer(pool, cfg)
	var actionWorkers sync.WaitGroup
	var core notespb.NotesServiceClient
	var events apb.CoreEventsServiceClient
	var workflowServer *automations.WorkflowServer
	if autoEnabled || geoConfig.Address != "" || calendarOwner > 0 {
		conn, err := grpcutil.Dial(cfg.CoreGRPCHost, cfg.CoreGRPCPort)
		if err != nil {
			logger.Fatal("Core action connection unavailable")
		}
		defer conn.Close()
		core = notespb.NewNotesServiceClient(conn)
		events = apb.NewCoreEventsServiceClient(conn)
	}
	if calendarOwner > 0 {
		actionWorkers.Go(func() {
			taskactions.Run(ctx, core, reminderServer.CalendarTaskQueue(), "calendar", calendarOwner, func() { logger.Warn("calendar task delivery failed; retry retained") })
		})
	}
	autoDone := make(chan struct{})
	if autoEnabled {
		owner, err := strconv.ParseInt(os.Getenv("ROOT_ID"), 10, 64)
		if err != nil || owner <= 0 {
			logger.Fatal("automations require positive ROOT_ID")
		}
		if err := autoStore.Check(ctx); err != nil {
			logger.Fatal("automation schema unavailable; run make migrate-automations")
		}
		if err := autoStore.RegisterMetrics(); err != nil {
			logger.Warn("automation metrics unavailable")
		}
		autoServer := &automations.Server{Store: autoStore, Owner: owner, Core: core, Events: events, Reminders: reminderServer}
		workflowServer = &automations.WorkflowServer{
			Store: autoStore, Owner: owner, Tasks: workflowTasks{core}, Reminders: workflowReminders{reminderServer},
			ReminderSources: reminderServer,
		}
		actionWorkers.Go(func() {
			taskactions.Run(ctx, core, autoStore.TaskQueue(), "automation", owner, func() { logger.Warn("automation task action failed; retry retained") })
		})
		apb.RegisterAutomationsServiceServer(grpcServer, autoServer)
		go func() {
			defer close(autoDone)
			autoServer.Run(ctx, func() { logger.Warn("automation event processing failed; retry retained") })
		}()
	} else {
		close(autoDone)
	}
	geoDone := make(chan struct{})
	if geoConfig.Address != "" {
		if err := geoStore.Check(ctx); err != nil {
			logger.Fatal("geofence schema unavailable; run make migrate-geo")
		}
		if err := geoStore.RegisterMetrics(); err != nil {
			logger.Warn("geofence metrics unavailable")
		}
		geoServer, conn, err := georeminders.New(geoStore, geoConfig)
		if err != nil {
			logger.Fatal("geofence client unavailable")
		}
		defer conn.Close()
		if workflowServer != nil {
			workflowServer.Location = geoServer.Location
			workflowServer.LocationToken = geoConfig.Token
		}

		configureGeoDelivery(geoServer, apns != nil)
		logger.Info("geofence delivery routes", zap.Bool("mobile_feed", true), zap.Bool("apns", geoServer.PushEnabled), zap.Bool("telegram", geoServer.TelegramDelivery))
		actionWorkers.Go(func() { geoStore.ConsumeMobileFeed(ctx, cfg.KafkaBootstrapServers, geoConfig.UserID, logger) })
		if geoServer.KafkaDelivery {
			actionWorkers.Go(func() {
				geoStore.PublishNotifications(ctx, cfg.KafkaBootstrapServers, geoConfig.UserID, !geoServer.PushEnabled, logger)
			})
			if geoServer.PushEnabled {
				actionWorkers.Go(func() { geoStore.ConsumeAPNS(ctx, cfg.KafkaBootstrapServers, geoConfig.UserID, apns, logger) })
			}
			if geoServer.TelegramDelivery {
				actionWorkers.Go(func() { geoStore.ConsumeTelegram(ctx, cfg.KafkaBootstrapServers, geoConfig.UserID, logger) })
			}
		} else {
			actionWorkers.Go(func() { geoStore.PublishMobileFeed(ctx, cfg.KafkaBootstrapServers, geoConfig.UserID, logger) })
		}
		geopb.RegisterGeoRemindersServiceServer(grpcServer, geoServer)
		actionWorkers.Go(func() {
			taskactions.Run(ctx, core, geoStore.TaskQueue(), "geo", geoConfig.UserID, func() { logger.Warn("geofence task action failed; retry retained") })
		})
		go func() {
			defer close(geoDone)
			ticker := time.NewTicker(10 * time.Second)
			defer ticker.Stop()
			for {
				pollCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
				if err := geoServer.Poll(pollCtx); err != nil && ctx.Err() == nil {
					logger.Warn("geofence event polling failed")
				}
				cancel()
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
	} else {
		close(geoDone)
	}
	if workflowServer != nil {
		apb.RegisterWorkflowsServiceServer(grpcServer, workflowServer)
		actionWorkers.Go(func() {
			workflowServer.Run(ctx, func() { logger.Warn("workflow processing failed; see execution history") })
		})
		if workflowServer.Location != nil {
			actionWorkers.Go(func() { pollWorkflowLocation(ctx, workflowServer) })
		}
	}
	pb.RegisterNotificationsServiceServer(grpcServer, reminderServer)
	grpcutil.RegisterHealth(grpcServer)

	go func() {
		logger.Info("starting gRPC server", zap.String("port", cfg.GRPCPort))
		if err := grpcServer.Serve(lis); err != nil {
			logger.Error("server stopped", zap.Error(err))
			lis.Close() //nolint:errcheck
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down gracefully...")
	grpcutil.StopWithTimeout(logger, grpcServer, grpcutil.DefaultStopTimeout)
	// Wait for the scheduler to flush in-flight Kafka publishes and release
	// its resources before the deferred pool.Close() runs.
	<-schedulerDone
	<-geoDone
	<-autoDone
	actionWorkers.Wait()
}
