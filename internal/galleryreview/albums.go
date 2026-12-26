package galleryreview

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxAlbumOffset = 10_000_000

type Cover struct {
	PhotoID string    `json:"photo_id"`
	Box     []float64 `json:"box"`
}

type Album struct {
	Revision    string `json:"revision,omitempty"`
	ID          string `json:"id"`
	Title       string `json:"title"`
	Label       string `json:"label"`
	PersonID    string `json:"person_id,omitempty"`
	Count       int    `json:"count"`
	Unconfirmed int    `json:"unconfirmed"`
	Cover       *Cover `json:"cover,omitempty"`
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

func (c *Client) Album(ctx context.Context, id string, offset int, pending bool) (AlbumPage, error) {
	if !validKey(id) || offset < 0 || offset > maxAlbumOffset {
		return AlbumPage{}, ErrInvalid
	}
	path := "albums/" + id + "?offset=" + strconv.Itoa(offset)
	if pending {
		path += "&pending=true"
	}
	var p AlbumPage
	if err := c.json(ctx, path, nil, &p); err != nil {
		return AlbumPage{}, err
	}
	total := p.Album.Count
	if pending {
		total = p.Album.Unconfirmed
	}
	if !p.Album.valid() || p.Album.ID != id || p.Offset != offset || p.People == nil || p.Faces == nil || p.Photos == nil ||
		len(p.Faces) != len(p.Photos) || len(p.Faces) != min(12, max(0, total-offset)) || p.More != (offset+len(p.Faces) < total) {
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
	seen := map[string]bool{}
	for i, face := range p.Faces {
		if !face.valid(id) || pending && face.Status != "pending" || seen[face.ID] || !p.Photos[i].valid() || face.PhotoID != p.Photos[i].ID {
			return AlbumPage{}, ErrUnavailable
		}
		seen[face.ID] = true
	}
	if len(p.Faces) > 0 && (p.Album.Cover == nil || p.Album.Cover.PhotoID != p.Faces[0].PhotoID || !slices.Equal(p.Album.Cover.Box, p.Faces[0].Box)) {
		return AlbumPage{}, ErrUnavailable
	}
	return p, nil
}
