package webapp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"notes-bot/internal/stash"
)

func (a *App) stashTags(w http.ResponseWriter, r *http.Request) {
	if a.Stash == nil {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q) > 1 || (len(q) == 1 && len(q["q"]) != 1) {
		mobileError(w, http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	result, err := a.Stash.TagSuggestions(ctx, q.Get("q"))
	stashJSON(w, result, err)
}

type stashTagRequest stash.TagUpdate

func (req *stashTagRequest) UnmarshalJSON(data []byte) error {
	var items []json.RawMessage
	if err := decodeMobileObject(data, map[string]any{"items": &items, "add": &req.Add, "remove": &req.Remove}); err != nil {
		return err
	}
	if len(items) < 1 || len(items) > 128 {
		return errMobileObject
	}
	req.Items = make([]stash.TagVersion, len(items))
	for i, raw := range items {
		item := &req.Items[i]
		if err := decodeMobileObject(raw, map[string]any{"id": &item.ID, "updated_at": &item.UpdatedAt}); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) stashUpdateTags(w http.ResponseWriter, r *http.Request) {
	if a.Stash == nil {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	if r.URL.RawQuery != "" {
		mobileError(w, http.StatusBadRequest)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 96<<10)
	var req stashTagRequest
	if !mobileDecode(w, r, &req) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	result, err := a.Stash.UpdateTags(ctx, stash.TagUpdate(req))
	stashJSON(w, result, err)
}
