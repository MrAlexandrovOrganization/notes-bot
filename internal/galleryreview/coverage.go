package galleryreview

import (
	"context"
	"encoding/json"
	"slices"
)

// All counters are required. Missing data must not look like a completed
// archive with no outstanding suggestions.
type PeopleCoverage struct {
	Total         *int `json:"total"`
	Assigned      *int `json:"assigned"`
	Pending       *int `json:"pending"`
	None          *int `json:"none"`
	Unknown       *int `json:"unknown"`
	Inapplicable  *int `json:"inapplicable"`
	Skip          *int `json:"skip"`
	Memberships   *int `json:"memberships"`
	PendingFaces  *int `json:"pending_faces"`
	SuggestedNone *int `json:"suggested_none"`
}

func (p PeopleCoverage) valid() bool {
	if p.Total == nil || *p.Total < 0 {
		return false
	}
	// Count unique media once, separately from face and membership counts.
	remaining := *p.Total
	for _, n := range []*int{p.Assigned, p.Pending, p.None, p.Unknown, p.Inapplicable, p.Skip} {
		if n == nil || *n < 0 || *n > remaining {
			return false
		}
		remaining -= *n
	}
	return remaining == 0 && p.Memberships != nil && *p.Memberships >= 0 &&
		p.PendingFaces != nil && *p.PendingFaces >= 0 &&
		p.SuggestedNone != nil && *p.SuggestedNone >= 0 && *p.SuggestedNone <= *p.Pending
}

func (c *Client) PeopleCoverage(ctx context.Context) (PeopleCoverage, error) {
	var reply PeopleCoverage
	if err := c.json(ctx, "people/coverage", nil, &reply); err != nil {
		return PeopleCoverage{}, err
	}
	if !reply.valid() {
		return PeopleCoverage{}, ErrUnavailable
	}
	return reply, nil
}

type PhotoRevision struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
}

type ConfirmNone struct {
	RequestID string          `json:"request_id"`
	Photos    []PhotoRevision `json:"photos"`
}

type ConfirmedPhotos struct {
	Count int `json:"count"`
}

// Only Gallery can verify scan results and revisions atomically. Preserve
// the client's request ID and original order across retries.
func (c *Client) ConfirmNone(ctx context.Context, req ConfirmNone) (ConfirmedPhotos, error) {
	return c.confirmPhotos(ctx, "people/confirm-none", req, req)
}

type AssignNoFaces struct {
	ConfirmNone
	PersonIDs []string `json:"person_ids"`
}

func validPersonIDs(ids []string) bool {
	return len(ids) > 0 && len(ids) <= 50 && distinctPersonIDs(ids)
}

func distinctPersonIDs(ids []string) bool {
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !validKey(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func (c *Client) AssignNoFaces(ctx context.Context, req AssignNoFaces) (ConfirmedPhotos, error) {
	if !validPersonIDs(req.PersonIDs) {
		return ConfirmedPhotos{}, ErrInvalid
	}
	return c.confirmPhotos(ctx, "people/assign-no-faces", req.ConfirmNone, req)
}

// An omitted source means add. Never turn a malformed replacement into an addition.
type RetagSource string

func (s *RetagSource) UnmarshalJSON(data []byte) error {
	var id string
	if *s != "" || json.Unmarshal(data, &id) != nil || !validKey(id) {
		return ErrInvalid
	}
	*s = RetagSource(id)
	return nil
}

type RetagPhotos struct {
	ConfirmNone
	SourceID  RetagSource `json:"source_id,omitempty"`
	PersonIDs []string    `json:"person_ids"`
}

func (c *Client) RetagPhotos(ctx context.Context, req RetagPhotos) (ConfirmedPhotos, error) {
	if !validPersonIDs(req.PersonIDs) {
		return ConfirmedPhotos{}, ErrInvalid
	}
	if src := string(req.SourceID); src != "" && (!validKey(src) || len(req.PersonIDs) != 1 || req.PersonIDs[0] == src) {
		return ConfirmedPhotos{}, ErrInvalid
	}
	return c.confirmPhotos(ctx, "people/retag", req.ConfirmNone, req)
}

type ClearPhotos struct {
	ConfirmNone
	Action    string      `json:"action"`
	SourceID  RetagSource `json:"source_id,omitempty"`
	Confirmed *bool       `json:"confirmed"`
	AddIDs    *[]string   `json:"add_ids,omitempty"`
	RemoveIDs *[]string   `json:"remove_ids,omitempty"`
}

func (req ClearPhotos) validAction() bool {
	switch req.Action {
	case "none", "remove":
		if req.AddIDs != nil || req.RemoveIDs != nil {
			return false
		}
		return req.Action == "none" && req.SourceID == "" || validKey(string(req.SourceID))
	case "update":
		if req.SourceID != "" || req.AddIDs == nil || req.RemoveIDs == nil {
			return false
		}
		add, remove := *req.AddIDs, *req.RemoveIDs
		return len(add) <= 50 && len(remove) <= 50 && len(add)+len(remove) > 0 &&
			distinctPersonIDs(slices.Concat(add, remove))
	default:
		return false
	}
}

// Only Gallery can verify the face evidence and explicit confirmation under
// the same lock as the photo revisions. Never infer confirmation here.
func (c *Client) ClearPhotos(ctx context.Context, req ClearPhotos) (ConfirmedPhotos, error) {
	if req.Confirmed == nil || !req.validAction() {
		return ConfirmedPhotos{}, ErrInvalid
	}
	return c.confirmPhotos(ctx, "people/clear", req.ConfirmNone, req)
}

func photoBatchIDs(requestID string, photos []PhotoRevision) map[string]bool {
	if !validKey(requestID) || len(photos) == 0 || len(photos) > 128 {
		return nil
	}
	seen := make(map[string]bool, len(photos))
	for _, p := range photos {
		if !digest.MatchString(p.ID) || !digest.MatchString(p.Revision) || seen[p.ID] {
			return nil
		}
		seen[p.ID] = true
	}
	return seen
}

func (c *Client) confirmPhotos(ctx context.Context, path string, req ConfirmNone, payload any) (ConfirmedPhotos, error) {
	if photoBatchIDs(req.RequestID, req.Photos) == nil {
		return ConfirmedPhotos{}, ErrInvalid
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return ConfirmedPhotos{}, ErrInvalid
	}
	var reply ConfirmedPhotos
	if err = c.json(ctx, path, body, &reply); err != nil {
		return ConfirmedPhotos{}, err
	}
	if reply.Count != len(req.Photos) {
		return ConfirmedPhotos{}, ErrUnavailable
	}
	return reply, nil
}

// Face-only assignments need not carry an archive label. The proxy can
// reject contradictory states, but scan eligibility belongs to Gallery.
func matchesPeopleFilter(filter string, a Assignment) bool {
	switch filter {
	case "":
		return true
	case "unmarked":
		return a.State == "none" || a.State == "inapplicable"
	case "unanswered":
		return a.State == "empty" || a.State == "later" || a.State == "unknown"
	case "pending":
		return a.State == "empty" || a.State == "later"
	case "suggested_none", "unverified_empty", "scan_failed":
		return a.State == "empty"
	case "assigned":
		return a.State == "selected" || a.State == "empty" || a.State == "later"
	case "skip":
		return a.State == "inapplicable" && bool(a.Skipped)
	case "none", "unknown", "inapplicable":
		return !bool(a.Skipped) && string(a.State) == filter
	default:
		return false
	}
}
