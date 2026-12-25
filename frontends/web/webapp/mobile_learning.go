package webapp

import (
	"errors"
	"io"
	"net/http"

	"notes-bot/internal/apkg"
	"notes-bot/internal/learning"
)

func (a *App) mobileLearning(w http.ResponseWriter, r *http.Request) {
	if a.Learning == nil {
		mobileError(w, 503)
		return
	}
	cards, err := a.Learning.Library(r.Context())
	if err != nil {
		mobileError(w, 503)
		return
	}
	if cards == nil {
		cards = []learning.Entry{}
	}
	mobileJSON(w, 200, cards)
}

func (a *App) mobileLearningImport(w http.ResponseWriter, r *http.Request) {
	if a.Learning == nil {
		mobileError(w, 503)
		return
	}
	if !a.learningImport.TryLock() {
		mobileError(w, 429)
		return
	}
	defer a.learningImport.Unlock()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, apkg.MaxBytes))
	if err != nil {
		mobileError(w, 413)
		return
	}
	parsed, err := apkg.Parse(body)
	if err != nil {
		// The parser exposes fixed diagnostics only, never archive data.
		mobileJSON(w, 422, map[string]string{"message": err.Error()})
		return
	}
	cards := make([]learning.Card, len(parsed))
	for i, c := range parsed {
		cards[i] = learning.Card{ID: c.ID, Deck: c.Deck, Front: c.Front, Back: c.Back, Source: c.Source, Tags: c.Tags}
	}
	changed, err := a.Learning.Import(r.Context(), cards)
	if errors.Is(err, learning.ErrLimit) {
		mobileJSON(w, 422, map[string]string{"message": "Библиотека превысит лимит в 10 000 карточек или 8 МиБ."})
		return
	}
	if err != nil {
		mobileError(w, 503)
		return
	}
	mobileJSON(w, 200, map[string]int64{"total": int64(len(cards)), "changed": changed})
}

func (a *App) mobileLearningRate(w http.ResponseWriter, r *http.Request) {
	if a.Learning == nil {
		mobileError(w, 503)
		return
	}
	var rating learning.Rating
	if !mobileDecode(w, r, &rating) {
		return
	}
	receipt, err := a.Learning.Rate(r.Context(), rating)
	switch {
	case errors.Is(err, learning.ErrInvalid):
		mobileError(w, 400)
	case errors.Is(err, learning.ErrConflict):
		mobileError(w, 409)
	case err != nil:
		mobileError(w, 503)
	default:
		mobileJSON(w, 200, receipt)
	}
}
