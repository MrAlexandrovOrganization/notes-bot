package webapp

import (
	"context"
	"errors"
	"net/http"
	"time"

	"notes-bot/internal/pomodoro"
)

type pomodoroStore interface {
	Read(context.Context, int64) (pomodoro.Snapshot, error)
	Save(context.Context, int64, int64, pomodoro.Timer) (pomodoro.Snapshot, error)
}

func (a *App) mobilePomodoro(w http.ResponseWriter, r *http.Request) {
	if a.Pomodoro == nil {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	var input struct {
		Revision *int64          `json:"revision"`
		Timer    *pomodoro.Timer `json:"timer"`
	}
	if r.Method == http.MethodPost {
		if !mobileDecode(w, r, &input) {
			return
		}
		if input.Revision == nil || *input.Revision < 0 || input.Timer == nil || !input.Timer.Valid() {
			mobileError(w, http.StatusBadRequest)
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var state pomodoro.Snapshot
	var err error
	if r.Method == http.MethodPost {
		state, err = a.Pomodoro.Save(ctx, a.Cfg.RootID, *input.Revision, *input.Timer)
	} else {
		state, err = a.Pomodoro.Read(ctx, a.Cfg.RootID)
	}
	switch {
	case errors.Is(err, pomodoro.ErrConflict):
		mobileError(w, http.StatusConflict)
	case err != nil:
		mobileError(w, http.StatusServiceUnavailable)
	default:
		mobileJSON(w, http.StatusOK, state)
	}
}
