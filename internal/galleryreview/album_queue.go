package galleryreview

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
)

type HiddenDecision struct {
	Action     string `json:"action"`
	DecisionID string `json:"decision_id"`
}

type QueueAlbum struct {
	Album
	ReviewState string           `json:"review_state,omitempty"`
	Similarity  *float64         `json:"similarity,omitempty"`
	Decision    *HiddenDecision  `json:"decision,omitempty"`
	Suggestion  *AlbumSuggestion `json:"suggestion,omitempty"`
}

// Pointers distinguish missing counts from a completed empty queue (0/0).
type QueuePreparation struct {
	Actionable *QueueActionable `json:"actionable,omitempty"`
	Ready      *int             `json:"ready"`
	Total      *int             `json:"total"`
}

// Counts describe the complete actionable snapshot, independent of how many
// unnamed groups have been recomputed or returned on this page.
type QueueActionable struct {
	Revision     string            `json:"revision"`
	Groups       *int              `json:"groups"`
	Faces        *int              `json:"faces"`
	Photos       *int              `json:"photos"`
	RankedGroups *int              `json:"ranked_groups"`
	Named        []QueueNamedGroup `json:"named"`
}

type QueueNamedGroup struct {
	AlbumID  string `json:"album_id"`
	PersonID string `json:"person_id"`
	Revision string `json:"revision"`
	Faces    int    `json:"faces"`
}

func (q QueueActionable) valid(person string) bool {
	if !digest.MatchString(q.Revision) || q.Named == nil || q.Groups == nil || q.Faces == nil ||
		q.Photos == nil || q.RankedGroups == nil || *q.Groups < len(q.Named) ||
		*q.Groups-len(q.Named) != *q.RankedGroups || *q.Photos < 0 || *q.Photos > *q.Faces ||
		(*q.Groups == 0) != (*q.Photos == 0) {
		return false
	}
	remaining := *q.Faces
	seen := make(map[string]bool, len(q.Named))
	for _, group := range q.Named {
		if !validKey(group.AlbumID) || seen[group.AlbumID] || !digest.MatchString(group.PersonID) ||
			!digest.MatchString(group.Revision) || person != "" && group.PersonID != person ||
			group.Faces < 1 || group.Faces > remaining {
			return false
		}
		remaining -= group.Faces
		seen[group.AlbumID] = true
	}
	return remaining >= *q.RankedGroups && (*q.RankedGroups != 0 || remaining == 0)
}

type AlbumQueue struct {
	Preparation *QueuePreparation `json:"preparation,omitempty"`
	Section     string            `json:"section"`
	Albums      []QueueAlbum      `json:"albums"`
	NextCursor  string            `json:"next_cursor,omitempty"`
}

func queueCursorValid(cursor string) bool {
	revision, id, ok := strings.Cut(cursor, ":")
	return ok && digest.MatchString(revision) && validKey(id)
}

func (a QueueAlbum) validReview() bool {
	s := a.Suggestion
	switch a.ReviewState {
	case "no_evidence", "pending":
		return s == nil && a.Similarity == nil
	case "weak", "qualified":
		if s == nil || s.SuggestionRevision == nil || a.Similarity == nil ||
			*a.Similarity < -1 || *a.Similarity > 1 {
			return false
		}
		if a.ReviewState == "qualified" {
			return s.validForCount(a.Count, true)
		}
		return s.Confidence == "weak" && s.ReferencePhotos >= 1 && s.MatchedPhotos == a.Count &&
			digest.MatchString(s.PersonID) && digest.MatchString(*s.SuggestionRevision)
	}
	return false
}

func (a QueueAlbum) validFor(section string, singletons bool) bool {
	if !a.valid() || a.Revision == "" || (a.Label != "") != (section == "named") {
		return false
	}
	if section != "named" && a.Unconfirmed != a.Count {
		return false
	}
	if section == "review" {
		return singletons && a.Decision == nil && a.validReview()
	}
	if a.ReviewState != "" || a.Similarity != nil {
		return false
	}
	if section == "hidden" {
		d := a.Decision
		return a.Suggestion == nil && d != nil && validKey(d.DecisionID) && (d.Action == "ignore" || d.Action == "none")
	}
	if a.Decision != nil {
		return false
	}
	s := a.Suggestion
	if section == "named" || section == "unnamed" {
		return s == nil
	}
	return s != nil && s.SuggestionRevision != nil && s.validForCount(a.Count, singletons)
}

// Empty pages may still carry a continuation. A cursor must always advance.
func (c *Client) ReadAlbumQueue(ctx context.Context, section, cursor, person string, singletons bool) (AlbumQueue, error) {
	switch section {
	case "review":
		if !singletons {
			return AlbumQueue{}, ErrInvalid
		}
	case "named", "unnamed", "suggestions", "dismissed", "hidden":
	default:
		return AlbumQueue{}, ErrInvalid
	}
	q := url.Values{"section": {section}}
	if (singletons || person != "") && section != "suggestions" && section != "dismissed" && section != "review" {
		return AlbumQueue{}, ErrInvalid
	}
	if person != "" {
		if !digest.MatchString(person) {
			return AlbumQueue{}, ErrInvalid
		}
		q.Set("person_id", person)
	}
	if singletons {
		q.Set("singletons", "1")
	}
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
	if p := page.Preparation; p != nil {
		if (section != "suggestions" && section != "dismissed" && section != "review") || p.Ready == nil || p.Total == nil ||
			*p.Ready < 0 || *p.Ready > *p.Total ||
			p.Actionable != nil && (section != "review" || !p.Actionable.valid(person)) {
			return AlbumQueue{}, ErrUnavailable
		}
	}
	seen := make(map[string]bool, len(page.Albums))
	for _, a := range page.Albums {
		if !a.validFor(section, singletons) || seen[a.ID] || person != "" && (a.Suggestion == nil || a.Suggestion.PersonID != person) {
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

type AlbumDecision struct {
	RequestID  string    `json:"request_id"`
	AlbumID    string    `json:"album_id"`
	Revision   string    `json:"revision"`
	Action     string    `json:"action"`
	DecisionID albumText `json:"decision_id,omitempty"`
}

type AlbumDecisionResult struct {
	RequestID string `json:"request_id"`
	AlbumID   string `json:"album_id"`
	Revision  string `json:"revision"`
	Action    string `json:"action"`
	Count     int    `json:"count"`
}

func (a AlbumDecision) valid() bool {
	if !validKey(a.RequestID) || !validKey(a.AlbumID) || !digest.MatchString(a.Revision) {
		return false
	}
	switch a.Action {
	case "ignore", "none", "confirm_none":
		return a.DecisionID == ""
	case "restore":
		return validKey(string(a.DecisionID))
	}
	return false
}

// A lost response can be replayed after the album changes. Accept only the
// receipt for the exact request, without reading or mutating individual photos.
func (c *Client) DecideAlbum(ctx context.Context, req AlbumDecision) (AlbumDecisionResult, error) {
	if !req.valid() {
		return AlbumDecisionResult{}, ErrInvalid
	}
	body, err := json.Marshal(req)
	if err != nil {
		return AlbumDecisionResult{}, ErrInvalid
	}
	var reply AlbumDecisionResult
	if err := c.json(ctx, "albums/decision", body, &reply); err != nil {
		return AlbumDecisionResult{}, err
	}
	if reply.RequestID != req.RequestID || reply.AlbumID != req.AlbumID || reply.Revision != req.Revision || reply.Action != req.Action ||
		reply.Count < 1 || req.Action == "confirm_none" && reply.Count > maxAlbumConfirmNone {
		return AlbumDecisionResult{}, ErrUnavailable
	}
	return reply, nil
}
