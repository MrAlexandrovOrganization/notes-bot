package galleryreview

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"time"
)

// The chronological archive has its own opaque keyset cursor. Unlike the
// randomized review queue it includes answered and deferred photos.
var archiveCursor = regexp.MustCompile(`^[a-zA-Z0-9_-]{0,160}$`)

type Assignment struct {
	Revision string   `json:"revision"`
	Values   []string `json:"values"`
	IDs      []string `json:"ids"`
}

type Photo struct {
	ID      string     `json:"id"`
	TakenAt *time.Time `json:"taken_at,omitempty"`
	Tags    []string   `json:"tags"`
	People  Assignment `json:"people"`
	Places  Assignment `json:"places"`
}

type ArchivePage struct {
	Photos     []Photo `json:"photos"`
	NextCursor string  `json:"next_cursor"`
}

func validAssignment(values, ids []string) bool {
	if values == nil || ids == nil || len(values) != len(ids) || len(values) > 50 {
		return false
	}
	seen := map[string]bool{}
	for i, id := range ids {
		if values[i] == "" || id != "" && (!validKey(id) || seen[id]) {
			return false
		}
		seen[id] = true
	}
	return true
}

func (a Action) validEdit() bool {
	var values []string
	return a.Target == "" && json.Unmarshal([]byte(a.Value), &values) == nil && validAssignment(values, a.IDs)
}

func (p Photo) valid() bool {
	if !digest.MatchString(p.ID) || p.Tags == nil {
		return false
	}
	for _, a := range []Assignment{p.People, p.Places} {
		if !digest.MatchString(a.Revision) || !validAssignment(a.Values, a.IDs) {
			return false
		}
	}
	return true
}

func (c *Client) Archive(ctx context.Context, cursor, period, tag string, limit int) (ArchivePage, error) {
	if limit < 1 || limit > 100 || !archiveCursor.MatchString(cursor) || len(period) > 10 || len(tag) > 512 {
		return ArchivePage{}, ErrInvalid
	}
	// Gallery owns the calendar and tag normalization used by the website.
	q := url.Values{"limit": {strconv.Itoa(limit)}, "cursor": {cursor}, "period": {period}, "tag": {tag}}
	var page ArchivePage
	if err := c.json(ctx, "archive?"+q.Encode(), nil, &page); err != nil {
		return ArchivePage{}, err
	}
	if page.Photos == nil || len(page.Photos) > limit || !archiveCursor.MatchString(page.NextCursor) || page.NextCursor != "" && (page.NextCursor == cursor || len(page.Photos) == 0) {
		return ArchivePage{}, ErrUnavailable
	}
	seen := map[string]bool{}
	for _, p := range page.Photos {
		if !p.valid() || seen[p.ID] {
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
