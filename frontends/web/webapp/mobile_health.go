package webapp

import (
	"context"
	"errors"
	"net/http"

	"notes-bot/internal/health"
)

type appleHealthStore interface {
	SaveApple(context.Context, []health.Sample, []string) error
}

// The signed mobile session is for the single configured Notes owner.
// The route is not registered on web and cannot read past measurements.
func (a *App) mobileHealthApple(w http.ResponseWriter, r *http.Request) {
	if a.Health == nil {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	var input struct {
		Samples []struct {
			health.Sample
			RequiredValue *float64 `json:"value"`
		} `json:"samples"`
		Deleted []string `json:"deleted"`
	}
	if !mobileDecode(w, r, &input) {
		return
	}
	samples := make([]health.Sample, len(input.Samples))
	for i, item := range input.Samples {
		if item.RequiredValue == nil {
			mobileError(w, http.StatusBadRequest)
			return
		}
		samples[i] = item.Sample
		samples[i].Value = *item.RequiredValue
	}
	err := a.Health.SaveApple(r.Context(), samples, input.Deleted)
	switch {
	case errors.Is(err, health.ErrInvalid):
		mobileError(w, http.StatusBadRequest)
	case err != nil:
		mobileError(w, http.StatusServiceUnavailable)
	default:
		mobileJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}
