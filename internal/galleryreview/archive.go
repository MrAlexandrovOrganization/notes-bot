package galleryreview

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"time"
)

// The chronological archive has its own opaque keyset cursor. Unlike the
// randomized review queue it includes answered and deferred photos.
var archiveCursor = regexp.MustCompile(`^[a-zA-Z0-9_-]{0,160}$`)

// Older Gallery versions omit state. Preserve that distinction on the wire:
// an empty list alone cannot tell a cleared field from an explicit answer.
type AssignmentState string

// Gallery only sends this flag for an explicit decision to skip people.
// The associated state stays "inapplicable" for older clients.
type SkipFlag bool

func (s *SkipFlag) UnmarshalJSON(data []byte) error {
	if string(data) != "true" {
		return ErrUnavailable
	}
	*s = true
	return nil
}

func explicitAnswer(value string) bool {
	return value == "none" || value == "unknown" || value == "inapplicable"
}

func (s *AssignmentState) UnmarshalJSON(data []byte) error {
	var value string
	if json.Unmarshal(data, &value) != nil {
		return ErrUnavailable
	}
	if value != "empty" && value != "selected" && value != "later" && !explicitAnswer(value) {
		return ErrUnavailable
	}
	*s = AssignmentState(value)
	return nil
}

type Assignment struct {
	HasConfirmedFaces *bool           `json:"has_confirmed_faces,omitempty"`
	ConfirmedIDs      *[]string       `json:"confirmed_ids,omitempty"`
	ConfirmedConflict bool            `json:"confirmed_conflict,omitempty"`
	Revision          string          `json:"revision"`
	State             AssignmentState `json:"state,omitempty"`
	Skipped           SkipFlag        `json:"skipped,omitempty"`
	Values            []string        `json:"values"`
	IDs               []string        `json:"ids"`
}

type Photo struct {
	TopicTags       *[]string  `json:"topic_tags,omitempty"`
	TagRevision     string     `json:"tag_revision,omitempty"`
	InboxReason     string     `json:"inbox_reason,omitempty"`
	PendingAlbumIDs *[]string  `json:"pending_album_ids,omitempty"`
	ID              string     `json:"id"`
	TakenAt         *time.Time `json:"taken_at,omitempty"`
	DateSource      string     `json:"date_source,omitempty"`
	Tags            []string   `json:"tags"`
	People          Assignment `json:"people"`
	Places          Assignment `json:"places"`
}

type ArchivePage struct {
	Photos     []Photo `json:"photos"`
	NextCursor string  `json:"next_cursor"`
}

func validLabels(values []string) bool {
	return values != nil && len(values) <= 50 && !slices.Contains(values, "")
}

func validAssignment(values, ids []string) bool {
	if !validLabels(values) || ids == nil || len(values) != len(ids) {
		return false
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if id != "" && (!validKey(id) || seen[id]) {
			return false
		}
		seen[id] = true
	}
	return true
}

func (a Action) validAnswer() bool {
	if a.Target != "" {
		return false
	}
	if explicitAnswer(a.Value) || a.Kind == "people" && a.Value == "skip" {
		return a.Op == "answer" || a.IDs != nil && len(a.IDs) == 0
	}
	var values []string
	if json.Unmarshal([]byte(a.Value), &values) != nil {
		return false
	}
	if a.Op == "answer" {
		return len(values) > 0 && validLabels(values)
	}
	return validAssignment(values, a.IDs)
}

// Both fields are absent on older servers. Faces without a linked person
// still require confirmation, so true with an empty list is meaningful.
func (a Assignment) validFaceEvidence() bool {
	if a.HasConfirmedFaces == nil || a.ConfirmedIDs == nil {
		return a.HasConfirmedFaces == nil && a.ConfirmedIDs == nil
	}
	return len(*a.ConfirmedIDs) == 0 || *a.HasConfirmedFaces && distinctPersonIDs(*a.ConfirmedIDs)
}

func (p Photo) valid() bool {
	// Older Gallery releases omit both fields. An explicit [] is editable.
	if p.TopicTags != nil || p.TagRevision != "" {
		if p.TopicTags == nil || !digest.MatchString(p.TagRevision) || !validTopicTags(*p.TopicTags) {
			return false
		}
	}
	if !p.People.validFaceEvidence() || p.Places.HasConfirmedFaces != nil || p.Places.ConfirmedIDs != nil {
		return false
	}
	if !digest.MatchString(p.ID) || p.Tags == nil {
		return false
	}
	if p.DateSource != "" && (p.TakenAt == nil || p.DateSource != "metadata" && p.DateSource != "filename") {
		return false
	}
	if p.Places.ConfirmedConflict || p.People.ConfirmedConflict && p.People.State != "none" && p.People.State != "inapplicable" {
		return false
	}
	if p.Places.Skipped || p.People.Skipped && p.People.State != "inapplicable" {
		return false
	}
	for _, a := range []Assignment{p.People, p.Places} {
		if !digest.MatchString(a.Revision) || !validAssignment(a.Values, a.IDs) {
			return false
		}
		if a.State != "" && (a.State == "selected") != (len(a.Values) > 0) {
			return false
		}
	}
	return true
}

func (c *Client) Archive(ctx context.Context, cursor, period, tag, people string, limit int) (ArchivePage, error) {
	if limit < 1 || limit > 100 || !archiveCursor.MatchString(cursor) || len(period) > 10 || len(tag) > 512 {
		return ArchivePage{}, ErrInvalid
	}
	// Gallery owns the calendar and tag normalization used by the website.
	q := url.Values{"limit": {strconv.Itoa(limit)}, "cursor": {cursor}, "period": {period}, "tag": {tag}}
	if people != "" {
		switch people {
		case "inbox_outside", "inbox_grouped", "inbox_extra_faces", "inbox_suggested_none", "inbox_scan_pending", "inbox_scan_failed", "inbox_unverified_empty", "inbox_no_faces", "inbox_manual":
		case "unmarked", "unanswered", "pending", "assigned", "none", "unknown", "inapplicable", "skip", "suggested_none", "unverified_empty", "scan_failed":
		default:
			return ArchivePage{}, ErrInvalid
		}
		q.Set("people", people)
	}
	var page ArchivePage
	if err := c.json(ctx, "archive?"+q.Encode(), nil, &page); err != nil {
		return ArchivePage{}, err
	}
	if page.Photos == nil || len(page.Photos) > limit || !archiveCursor.MatchString(page.NextCursor) || page.NextCursor != "" && (page.NextCursor == cursor || len(page.Photos) == 0) {
		return ArchivePage{}, ErrUnavailable
	}
	seen := map[string]bool{}
	for i, p := range page.Photos {
		if !p.valid() || seen[p.ID] || i > 0 && !timelineBefore(page.Photos[i-1], p) {
			return ArchivePage{}, ErrUnavailable
		}
		// Reject an unfiltered response instead of dropping photos locally
		// and returning a cursor for a different set of results.
		if !p.matchesArchiveFilter(people) {
			return ArchivePage{}, ErrUnavailable
		}
		seen[p.ID] = true
	}
	return page, nil
}

func (c *Client) ArchivePhoto(ctx context.Context, id string) (Photo, error) {
	if !digest.MatchString(id) {
		return Photo{}, ErrInvalid
	}
	var photo Photo
	if err := c.json(ctx, "photos/"+id+"/archive", nil, &photo); err != nil {
		return Photo{}, err
	}
	if !photo.valid() || photo.ID != id {
		return Photo{}, ErrUnavailable
	}
	return photo, nil
}
