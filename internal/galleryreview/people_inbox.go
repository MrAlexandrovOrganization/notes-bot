package galleryreview

import (
	"context"
	"strings"
)

// All buckets except Additional partition unique photos. Keep absence distinct
// from a verified zero and subtract each count to avoid summed integer overflow.
type PeopleInbox struct {
	Total           *int `json:"total"`
	Resolved        *int `json:"resolved"`
	Hidden          *int `json:"hidden"`
	Remaining       *int `json:"remaining"`
	Grouped         *int `json:"grouped"`
	ExtraFaces      *int `json:"extra_faces"`
	SuggestedNone   *int `json:"suggested_none"`
	ScanPending     *int `json:"scan_pending"`
	ScanFailed      *int `json:"scan_failed"`
	UnverifiedEmpty *int `json:"unverified_empty"`
	Manual          *int `json:"manual"`
	Additional      *int `json:"additional"`
}

func partitionPhotos(total *int, parts ...*int) bool {
	if total == nil || *total < 0 {
		return false
	}
	left := *total
	for _, part := range parts {
		if part == nil || *part < 0 || *part > left {
			return false
		}
		left -= *part
	}
	return left == 0
}

func (c *Client) PeopleInbox(ctx context.Context) (PeopleInbox, error) {
	var v PeopleInbox
	if err := c.json(ctx, "people/inbox", nil, &v); err != nil {
		return PeopleInbox{}, err
	}
	if !partitionPhotos(v.Total, v.Resolved, v.Hidden, v.Remaining) ||
		!partitionPhotos(v.Remaining, v.Grouped, v.ExtraFaces, v.SuggestedNone,
			v.ScanPending, v.ScanFailed, v.UnverifiedEmpty, v.Manual) ||
		v.Additional == nil || *v.Additional < 0 || *v.Additional > *v.Remaining {
		return PeopleInbox{}, ErrUnavailable
	}
	return v, nil
}

func (p Photo) matchesArchiveFilter(filter string) bool {
	reason, inbox := strings.CutPrefix(filter, "inbox_")
	if !inbox {
		return p.InboxReason == "" && p.PendingAlbumIDs == nil && matchesPeopleFilter(filter, p.People)
	}
	matches := reason == p.InboxReason || (reason == "outside" && p.InboxReason != "grouped") ||
		(reason == "no_faces" && (p.InboxReason == "suggested_none" || p.InboxReason == "unverified_empty"))
	if p.PendingAlbumIDs == nil || !matches {
		return false
	}
	last := ""
	for _, id := range *p.PendingAlbumIDs {
		if !validKey(id) || id <= last {
			return false
		}
		last = id
	}
	switch p.InboxReason {
	case "grouped", "extra_faces":
		return last != "" && (p.People.State == "empty" || p.People.State == "later" ||
			p.People.State == "selected" || p.People.State == "unknown")
	case "manual":
		return last == "" && (p.People.State == "unknown" || p.People.State == "later")
	case "scan_pending", "scan_failed", "unverified_empty", "suggested_none":
		return last == "" && p.People.State == "empty"
	}
	return false
}
