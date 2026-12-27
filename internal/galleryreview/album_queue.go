package galleryreview

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
)

type QueueSuggestion struct {
	AlbumSuggestion
	SuggestionRevision string `json:"suggestion_revision"`
}

type QueueAlbum struct {
	Album
	Suggestion *QueueSuggestion `json:"suggestion,omitempty"`
}

type AlbumQueue struct {
	Section    string       `json:"section"`
	Albums     []QueueAlbum `json:"albums"`
	NextCursor string       `json:"next_cursor,omitempty"`
}

func queueCursorValid(cursor string) bool {
	revision, id, ok := strings.Cut(cursor, ":")
	return ok && digest.MatchString(revision) && validKey(id)
}

func (a QueueAlbum) validFor(section string) bool {
	if !a.valid() || a.Revision == "" || (a.Label != "") != (section == "named") {
		return false
	}
	if section != "named" && a.Unconfirmed != a.Count {
		return false
	}
	s := a.Suggestion
	if section == "named" || section == "unnamed" {
		return s == nil
	}
	return s != nil && digest.MatchString(s.PersonID) && digest.MatchString(s.SuggestionRevision) &&
		a.Count >= 2 && s.MatchedPhotos == a.Count && s.ReferencePhotos >= 2 && (s.Confidence == "strong" || s.Confidence == "possible")
}

// Empty pages may still carry a continuation. A cursor must always advance.
func (c *Client) ReadAlbumQueue(ctx context.Context, section, cursor string) (AlbumQueue, error) {
	switch section {
	case "named", "unnamed", "suggestions", "dismissed":
	default:
		return AlbumQueue{}, ErrInvalid
	}
	q := url.Values{"section": {section}}
	if cursor != "" {
		if !queueCursorValid(cursor) {
			return AlbumQueue{}, ErrInvalid
		}
		q.Set("cursor", cursor)
	}
	var page AlbumQueue
	if err := c.json(ctx, "albums/queue?"+q.Encode(), nil, &page); err != nil {
		return AlbumQueue{}, err
	}
	if page.Section != section || page.Albums == nil || len(page.Albums) > 24 ||
		page.NextCursor != "" && (!queueCursorValid(page.NextCursor) || page.NextCursor == cursor) {
		return AlbumQueue{}, ErrUnavailable
	}
	seen := make(map[string]bool, len(page.Albums))
	for _, a := range page.Albums {
		if !a.validFor(section) || seen[a.ID] {
			return AlbumQueue{}, ErrUnavailable
		}
		seen[a.ID] = true
	}
	return page, nil
}

type SuggestionDecision struct {
	RequestID          string `json:"request_id"`
	AlbumID            string `json:"album_id"`
	Revision           string `json:"revision"`
	PersonID           string `json:"person_id"`
	SuggestionRevision string `json:"suggestion_revision"`
	Action             string `json:"action"`
}

type SuggestionDecisionResult struct {
	Dismissed *bool `json:"dismissed"`
}

func (c *Client) DecideSuggestion(ctx context.Context, req SuggestionDecision) (SuggestionDecisionResult, error) {
	if !validKey(req.RequestID) || !validKey(req.AlbumID) || !digest.MatchString(req.Revision) || !digest.MatchString(req.PersonID) || !digest.MatchString(req.SuggestionRevision) ||
		req.Action != "dismiss" && req.Action != "restore" {
		return SuggestionDecisionResult{}, ErrInvalid
	}
	body, err := json.Marshal(req)
	if err != nil {
		return SuggestionDecisionResult{}, ErrInvalid
	}
	var reply SuggestionDecisionResult
	if err := c.json(ctx, "albums/suggestion-decision", body, &reply); err != nil {
		return SuggestionDecisionResult{}, err
	}
	if reply.Dismissed == nil || *reply.Dismissed != (req.Action == "dismiss") {
		return SuggestionDecisionResult{}, ErrUnavailable
	}
	return reply, nil
}
