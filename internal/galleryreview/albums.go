package galleryreview

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxAlbumConfirmNone = 128

const maxAlbumOffset = 10_000_000

type Cover struct {
	PhotoID string    `json:"photo_id"`
	Box     []float64 `json:"box"`
}

type Album struct {
	CanConfirmNone bool   `json:"can_confirm_none,omitempty"`
	Revision       string `json:"revision,omitempty"`
	ID             string `json:"id"`
	Title          string `json:"title"`
	Label          string `json:"label"`
	PersonID       string `json:"person_id,omitempty"`
	Count          int    `json:"count"`
	Unconfirmed    int    `json:"unconfirmed"`
	Cover          *Cover `json:"cover,omitempty"`
}

type AlbumList struct {
	Albums  []Album `json:"albums"`
	More    bool    `json:"more"`
	Scope   string  `json:"scope"`
	Scanned int     `json:"scanned"`
	Pending int     `json:"pending"`
}

// Only Gallery can verify or renew the proof. A pending face has no revision.
// A saved mark has a UUID revision, unlike the hex revisions in Photo.
type FaceRef struct {
	PhotoID  string `json:"photo_id"`
	Key      string `json:"key"`
	Revision string `json:"revision"`
	AlbumID  string `json:"album_id"`
	Proof    string `json:"proof"`
}

type Face struct {
	Cover
	ID       string  `json:"id"`
	GroupID  string  `json:"group_id"`
	Status   string  `json:"status"`
	Label    string  `json:"label,omitempty"`
	PersonID string  `json:"person_id,omitempty"`
	Ref      FaceRef `json:"ref"`
}

type AlbumPage struct {
	Order              string           `json:"order,omitempty"`
	Section            string           `json:"section,omitempty"`
	TimelineRevision   string           `json:"timeline_revision,omitempty"`
	DirectoryAvailable *bool            `json:"directory_available,omitempty"`
	Album              Album            `json:"album"`
	Faces              []Face           `json:"faces"`
	Photos             []Photo          `json:"photos"`
	People             []directoryEntry `json:"people"`
	Matches            struct{}         `json:"matches"`
	Offset             int              `json:"offset"`
	More               bool             `json:"more"`
}

func (c Cover) valid() bool {
	if !digest.MatchString(c.PhotoID) || len(c.Box) != 4 {
		return false
	}
	// Gallery stores normalized x, y, width, height with rounding tolerance.
	x, y, w, h := c.Box[0], c.Box[1], c.Box[2], c.Box[3]
	return x >= 0 && y >= 0 && w > 0 && h > 0 && x+w <= 1.000001 && y+h <= 1.000001
}

func validCaption(s string) bool {
	return strings.TrimSpace(s) != "" && !strings.ContainsFunc(s, unicode.IsControl) && utf8.RuneCountInString(s) <= 48
}

func (a Album) valid() bool {
	if a.CanConfirmNone && (a.Label != "" || a.PersonID != "" || a.Revision == "" || a.Count != a.Unconfirmed || a.Count > maxAlbumConfirmNone) {
		return false
	}
	return validKey(a.ID) && (a.Revision == "" || digest.MatchString(a.Revision)) && validCaption(a.Title) && a.Count > 0 && a.Unconfirmed >= 0 && a.Unconfirmed <= a.Count &&
		(a.Label == "" && a.PersonID == "" || validCaption(a.Label) && (a.PersonID == "" || digest.MatchString(a.PersonID))) &&
		(a.Cover == nil || a.Cover.valid())
}

func (r FaceRef) valid() bool {
	return digest.MatchString(r.PhotoID) && digest.MatchString(r.Key) && validKey(r.AlbumID) &&
		(r.Revision == "" || validKey(r.Revision)) && digest.MatchString(r.Proof)
}

func (f Face) valid(album string) bool {
	if !f.Cover.valid() || !f.Ref.valid() || f.Ref.Key != f.ID || f.Ref.PhotoID != f.PhotoID ||
		f.GroupID != album || f.Ref.AlbumID != album {
		return false
	}
	switch f.Status {
	case "pending":
		return f.Ref.Revision == "" && f.Label == "" && f.PersonID == ""
	case "confirmed":
		return f.Ref.Revision != "" && validCaption(f.Label) && (f.PersonID == "" || digest.MatchString(f.PersonID))
	}
	return false
}

func (c *Client) Albums(ctx context.Context, offset int) (AlbumList, error) {
	if offset < 0 || offset > maxAlbumOffset {
		return AlbumList{}, ErrInvalid
	}
	var list AlbumList
	if err := c.json(ctx, "albums?offset="+strconv.Itoa(offset), nil, &list); err != nil {
		return AlbumList{}, err
	}
	if list.Albums == nil || len(list.Albums) > 60 || list.More && len(list.Albums) != 60 ||
		list.Scanned < 0 || list.Pending < 0 || (list.Scope != "selected" && list.Scope != "new" && list.Scope != "archive") {
		return AlbumList{}, ErrUnavailable
	}
	seen := map[string]bool{}
	for _, album := range list.Albums {
		if !album.valid() || album.Cover == nil || seen[album.ID] {
			return AlbumList{}, ErrUnavailable
		}
		seen[album.ID] = true
	}
	return list, nil
}

// Keep legacy pagination independent of the timeline's two revision guards.
func (c *Client) Album(ctx context.Context, id string, offset int, pending bool) (AlbumPage, error) {
	return c.ReadAlbum(ctx, id, AlbumQuery{Offset: offset, Pending: pending})
}

type AlbumQuery struct {
	Offset                     int
	Pending                    bool
	Order, Section             string
	Revision, TimelineRevision string
}

func (q AlbumQuery) params() (url.Values, error) {
	if q.Offset < 0 || q.Offset > maxAlbumOffset {
		return nil, ErrInvalid
	}
	values := url.Values{"offset": {strconv.Itoa(q.Offset)}}
	if q.Order == "" {
		if q.Section != "" || q.Revision != "" || q.TimelineRevision != "" {
			return nil, ErrInvalid
		}
		if q.Pending {
			values.Set("pending", "true")
		}
		return values, nil
	}
	if q.Order != "timeline" || q.Pending || q.Section != "all" && q.Section != "confirmed" && q.Section != "pending" {
		return nil, ErrInvalid
	}
	values.Set("order", q.Order)
	values.Set("section", q.Section)
	for key, revision := range map[string]string{"revision": q.Revision, "timeline_revision": q.TimelineRevision} {
		if revision != "" {
			if !digest.MatchString(revision) {
				return nil, ErrInvalid
			}
			values.Set(key, revision)
		}
	}
	return values, nil
}

func (c *Client) ReadAlbum(ctx context.Context, id string, q AlbumQuery) (AlbumPage, error) {
	if q.Order == "timeline" && q.Section == "" {
		q.Section = "all"
	}
	params, err := q.params()
	if !validKey(id) || err != nil {
		return AlbumPage{}, ErrInvalid
	}
	var p AlbumPage
	if err := c.json(ctx, "albums/"+id+"?"+params.Encode(), nil, &p); err != nil {
		return AlbumPage{}, err
	}
	if !p.Album.valid() || p.Album.ID != id || p.Offset != q.Offset || p.People == nil || p.Faces == nil || p.Photos == nil ||
		p.Order != q.Order || p.Section != q.Section || len(p.Faces) != len(p.Photos) {
		return AlbumPage{}, ErrUnavailable
	}
	if q.Order == "timeline" {
		if !digest.MatchString(p.Album.Revision) || !digest.MatchString(p.TimelineRevision) || len(p.Faces) == 0 && p.Album.Cover != nil {
			return AlbumPage{}, ErrUnavailable
		}
		if q.Revision != "" && q.Revision != p.Album.Revision || q.TimelineRevision != "" && q.TimelineRevision != p.TimelineRevision {
			return AlbumPage{}, ErrConflict
		}
	} else if p.TimelineRevision != "" {
		return AlbumPage{}, ErrUnavailable
	}
	total := p.Album.Count
	confirmed := p.Album.Count - p.Album.Unconfirmed
	if q.Pending || q.Section == "pending" {
		total = p.Album.Unconfirmed
	} else if q.Section == "confirmed" {
		total = confirmed
	}
	if len(p.Faces) != min(12, max(0, total-q.Offset)) || p.More != (q.Offset+len(p.Faces) < total) {
		return AlbumPage{}, ErrUnavailable
	}
	// The face picker uses opaque Gallery aliases. Keep the existing archive
	// contract (including assignment IDs) for edits in the photo viewer.
	people := map[string]bool{}
	for _, person := range p.People {
		if !digest.MatchString(person.ID) || !validCaption(person.Name) || people[person.ID] {
			return AlbumPage{}, ErrUnavailable
		}
		people[person.ID] = true
	}
	pendingOnPage := 0
	seen, photos := map[string]bool{}, map[string]bool{}
	for i, face := range p.Faces {
		photo := p.Photos[i]
		if !face.valid(id) || q.Pending && face.Status != "pending" || seen[face.ID] || !photo.valid() || face.PhotoID != photo.ID {
			return AlbumPage{}, ErrUnavailable
		}
		if q.Order == "timeline" {
			// The all tab interleaves both statuses. Only a filtered section
			// can constrain a face's status by its position on a page.
			if q.Section != "all" && face.Status != q.Section || photos[photo.ID] || photo.TakenAt != nil && photo.DateSource == "" {
				return AlbumPage{}, ErrUnavailable
			}
			if face.Status == "pending" {
				pendingOnPage++
			}
			if pendingOnPage > p.Album.Unconfirmed || i+1-pendingOnPage > confirmed {
				return AlbumPage{}, ErrUnavailable
			}
			if i > 0 && !timelineBefore(p.Photos[i-1], photo) {
				return AlbumPage{}, ErrUnavailable
			}
			photos[photo.ID] = true
		}
		seen[face.ID] = true
	}
	if len(p.Faces) > 0 && (p.Album.Cover == nil || p.Album.Cover.PhotoID != p.Faces[0].PhotoID || !slices.Equal(p.Album.Cover.Box, p.Faces[0].Box)) {
		return AlbumPage{}, ErrUnavailable
	}
	return p, nil
}

// Match PostgreSQL taken_at DESC NULLS LAST, photo_id ASC. Compare actual
// instants, since RFC 3339 offsets and fractional precision may differ.
func timelineBefore(a, b Photo) bool {
	if a.TakenAt == nil || b.TakenAt == nil {
		if a.TakenAt != b.TakenAt {
			return a.TakenAt != nil
		}
	} else if !a.TakenAt.Equal(*b.TakenAt) {
		return a.TakenAt.After(*b.TakenAt)
	}
	return a.ID < b.ID
}
