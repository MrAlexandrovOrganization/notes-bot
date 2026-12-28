package galleryreview

import (
	"context"
	"encoding/json"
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

func (c *Client) AssignNoFaces(ctx context.Context, req AssignNoFaces) (ConfirmedPhotos, error) {
	if len(req.PersonIDs) == 0 || len(req.PersonIDs) > 50 {
		return ConfirmedPhotos{}, ErrInvalid
	}
	seen := make(map[string]bool, len(req.PersonIDs))
	for _, id := range req.PersonIDs {
		if !validKey(id) || seen[id] {
			return ConfirmedPhotos{}, ErrInvalid
		}
		seen[id] = true
	}
	return c.confirmPhotos(ctx, "people/assign-no-faces", req.ConfirmNone, req)
}

func (c *Client) confirmPhotos(ctx context.Context, path string, req ConfirmNone, payload any) (ConfirmedPhotos, error) {
	if !validKey(req.RequestID) || len(req.Photos) == 0 || len(req.Photos) > 128 {
		return ConfirmedPhotos{}, ErrInvalid
	}
	seen := make(map[string]bool, len(req.Photos))
	for _, p := range req.Photos {
		if !digest.MatchString(p.ID) || !digest.MatchString(p.Revision) || seen[p.ID] {
			return ConfirmedPhotos{}, ErrInvalid
		}
		seen[p.ID] = true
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
