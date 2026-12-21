package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"notes-bot/internal/applog"
	"notes-bot/internal/health"
	"notes-bot/internal/health/huawei"
)

// The collector and local OAuth helper run without the Notes bot environment.
func healthCommand(args []string) bool {
	if len(args) < 2 || (args[1] != "huawei-sync" && args[1] != "huawei-auth") {
		return false
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	logger := applog.New("notes-health")
	if args[1] == "huawei-auth" {
		if len(args) != 3 || huawei.Authorize(ctx, args[2], os.Stdin, os.Stdout) != nil {
			logger.Fatal("Huawei authorization failed")
		}
		return true
	}
	store, err := health.Open(ctx, health.ComposeDatabase, "huawei", os.Getenv("NOTES_HEALTH_HUAWEI_PASSWORD"))
	if err != nil {
		logger.Fatal("Huawei database unavailable")
	}
	defer store.Close()
	if err := huawei.Run(ctx, "/var/lib/notes-huawei", store, logger); err != nil {
		logger.Fatal("Huawei synchronization stopped")
	}
	return true
}
