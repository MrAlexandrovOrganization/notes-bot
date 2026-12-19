package webapp

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"notes-bot/internal/commandstore"
)

type partStore interface {
	HasPart(context.Context, commandstore.Recording) (bool, error)
	SavePart(context.Context, commandstore.Recording, []byte, string) error
	Transcript(context.Context, commandstore.Recording) (string, error)
}

// Only the last part can produce a preview. Earlier parts and retries have
// no side effects on the diary, reminders or the set of reviewable drafts.
func (a *App) commandPart(w http.ResponseWriter, r *http.Request, p commandstore.Recording, data []byte) (string, bool) {
	store, ok := a.Commands.(partStore)
	if !ok || a.CommandWhisper == nil {
		mobileError(w, 503)
		return "", false
	}
	if !mobileOperationID.MatchString(p.ID) || p.Index < 0 || p.Count < 2 || p.Count > 2147483647 || p.Index >= p.Count || !validVoiceAudio(data, false) {
		mobileError(w, 400)
		return "", false
	}
	ctx := r.Context()
	found, err := store.HasPart(ctx, p)
	if err == nil && !found {
		var text string
		text, err = transcribePart(ctx, a.CommandWhisper, data)
		if err == nil && !strings.ContainsRune(text, 0) {
			err = store.SavePart(ctx, p, data, text)
		} else if err == nil {
			err = errInvalidVoice
		}
	}
	var transcript string
	if err == nil && p.Index+1 == p.Count {
		transcript, err = store.Transcript(ctx, p)
		if err == nil {
			return transcript, true
		}
	}
	switch {
	case err == nil:
		mobileJSON(w, 200, map[string]int{"received": p.Index + 1})
	case errors.Is(err, commandstore.ErrIncomplete):
		mobileError(w, 409)
	case errors.Is(err, commandstore.ErrTooLong):
		mobileError(w, 413)
	case errors.Is(err, errInvalidVoice):
		mobileError(w, 400)
	default:
		mobileError(w, 503)
	}
	return "", false
}
