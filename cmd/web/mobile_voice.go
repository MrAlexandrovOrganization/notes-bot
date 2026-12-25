package main

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"notes-bot/frontends/telegram/clients"
	"notes-bot/frontends/web/webapp"
	"notes-bot/internal/commandstore"
	"notes-bot/internal/diaryreview"
	"notes-bot/internal/env"
	"notes-bot/internal/learning"
	"notes-bot/internal/mobilevoice"
	"notes-bot/internal/pomodoro"
	"notes-bot/internal/voicejobs"
)

func openDatabase(ctx context.Context) (*pgxpool.Pool, error) {
	if os.Getenv("DB_PASSWORD") == "" {
		return nil, errors.New("DB_PASSWORD is required")
	}
	dbCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return voicejobs.NewPool(dbCtx,
		env.Str("DB_HOST", "localhost"), env.Str("DB_PORT", "5432"),
		env.Str("DB_NAME", "notifications"), env.Str("DB_USER", "notif"), os.Getenv("DB_PASSWORD"))
}

func startVoice(ctx context.Context, app *webapp.App, core *clients.CoreClient, mobileOnly bool) (func(), <-chan struct{}, error) {
	dbCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	pool, err := openDatabase(dbCtx)
	if err != nil {
		return nil, nil, err
	}
	store := &mobilevoice.Store{Pool: pool}
	if !mobileOnly {
		store = mobilevoice.NewWebStore(pool)
	} else {
		timer := pomodoro.Store{Pool: pool}
		if err := timer.CheckSchema(dbCtx); err != nil {
			pool.Close()
			return nil, nil, err
		}
		app.Pomodoro = timer
		commands := &commandstore.Store{Pool: pool}
		if err := commands.CheckSchema(dbCtx); err != nil {
			pool.Close()
			return nil, nil, err
		}
		app.Commands = commands
		reviews := diaryreview.New(pool)
		if err := reviews.CheckSchema(dbCtx); err != nil {
			pool.Close()
			return nil, nil, err
		}
		app.Review = reviews
		study := learning.New(pool, app.Cfg.RootID)
		if err := study.CheckSchema(dbCtx); err == nil {
			app.Learning = study
		} else {
			app.Logger.Warn("learning is unavailable, check make migrate-learning")
		}
		if model := os.Getenv("NOTES_COMMAND_MODEL"); model != "" {
			app.CommandModel = clients.NewLLMClient(app.Cfg.LLMHost, app.Cfg.LLMPort, model)
		}
	}
	if err := store.CheckSchema(dbCtx); err != nil {
		pool.Close()
		return nil, nil, err
	}
	whisper, err := clients.NewWhisperClient(env.Str("WHISPER_GRPC_HOST", "whisper-ingress"), env.Str("WHISPER_GRPC_PORT", "50053"))
	if err != nil {
		pool.Close()
		return nil, nil, errors.New("failed to configure voice Transcriber client")
	}
	app.Voice = store
	app.CommandWhisper = whisper
	worker := mobilevoice.NewWorker(store, whisper, core, app.Logger)
	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.Run(ctx)
	}()
	return func() {
		whisper.Close()
		pool.Close()
	}, done, nil
}
