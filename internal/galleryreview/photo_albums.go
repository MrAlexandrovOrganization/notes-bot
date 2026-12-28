package galleryreview

import (
	"context"
	"net/url"
	"strconv"
)

// PhotoAlbum.ID is the Notes person UUID. PersonID is the opaque alias used by face groups.
type PhotoAlbum struct {
	ID           string          `json:"id"`
	PersonID     string          `json:"person_id"`
	Label        string          `json:"label"`
	Count        int             `json:"count"`
	FaceCount    int             `json:"face_count"`
	FaceAlbumIDs []string        `json:"face_album_ids"`
	Cover        PhotoAlbumCover `json:"cover"`
	Revision     string          `json:"revision"`
}

type PhotoAlbumCover struct {
	PhotoID string    `json:"photo_id"`
	Box     []float64 `json:"box,omitempty"`
}

type PhotoAlbumsPage struct {
	Albums   []PhotoAlbum `json:"albums"`
	Offset   int          `json:"offset"`
	More     bool         `json:"more"`
	Revision string       `json:"revision"`
}

type PhotoAlbumPage struct {
	// Nil means the older Gallery did not report manual membership.
	ManualPhotoIDs *[]string  `json:"manual_photo_ids,omitempty"`
	Album          PhotoAlbum `json:"album"`
	Photos         []Photo    `json:"photos"`
	Faces          []Cover    `json:"faces"`
	Offset         int        `json:"offset"`
	More           bool       `json:"more"`
	Revision       string     `json:"revision"`
}

func (a PhotoAlbum) valid() bool {
	if !validKey(a.ID) || !digest.MatchString(a.PersonID) || !validCaption(a.Label) || !digest.MatchString(a.Revision) ||
		a.Count < 1 || a.FaceCount < 0 || a.FaceCount > a.Count || a.FaceAlbumIDs == nil || !digest.MatchString(a.Cover.PhotoID) {
		return false
	}
	seen := map[string]bool{}
	for _, id := range a.FaceAlbumIDs {
		if !validKey(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	if a.FaceCount == 0 {
		return a.Cover.Box == nil && len(seen) == 0
	}
	return Cover(a.Cover).valid()
}

type PhotoAlbumQuery struct {
	Offset, Limit int
	Revision      string
}

func (q PhotoAlbumQuery) params() (string, error) {
	if q.Offset < 0 || q.Offset > maxAlbumOffset || q.Limit < 1 || q.Limit > 60 ||
		(q.Offset > 0 || q.Revision != "") && !digest.MatchString(q.Revision) {
		return "", ErrInvalid
	}
	v := url.Values{"offset": {strconv.Itoa(q.Offset)}, "limit": {strconv.Itoa(q.Limit)}}
	if q.Revision != "" {
		v.Set("revision", q.Revision)
	}
	return "?" + v.Encode(), nil
}

func (q PhotoAlbumQuery) matches(offset, n int, more bool, rev string) bool {
	return offset == q.Offset && n <= q.Limit && (!more || n > 0) && digest.MatchString(rev) && (q.Revision == "" || q.Revision == rev)
}

func (c *Client) PhotoAlbums(ctx context.Context, q PhotoAlbumQuery) (PhotoAlbumsPage, error) {
	var p PhotoAlbumsPage
	params, err := q.params()
	if err != nil {
		return p, err
	}
	if err = c.json(ctx, "people/photo-albums"+params, nil, &p); err != nil {
		return PhotoAlbumsPage{}, err
	}
	if p.Albums == nil || !q.matches(p.Offset, len(p.Albums), p.More, p.Revision) {
		return PhotoAlbumsPage{}, ErrUnavailable
	}
	ids, aliases := map[string]bool{}, map[string]bool{}
	for _, a := range p.Albums {
		if !a.valid() || ids[a.ID] || aliases[a.PersonID] {
			return PhotoAlbumsPage{}, ErrUnavailable
		}
		ids[a.ID], aliases[a.PersonID] = true, true
	}
	return p, nil
}

func (c *Client) PhotoAlbum(ctx context.Context, id string, q PhotoAlbumQuery) (PhotoAlbumPage, error) {
	var p PhotoAlbumPage
	if !validKey(id) {
		return p, ErrInvalid
	}
	params, err := q.params()
	if err != nil {
		return p, err
	}
	if err = c.json(ctx, "people/photo-albums/"+id+params, nil, &p); err != nil {
		return PhotoAlbumPage{}, err
	}
	if !p.valid(id, q) {
		return PhotoAlbumPage{}, ErrUnavailable
	}
	return p, nil
}

func (p PhotoAlbumPage) valid(id string, q PhotoAlbumQuery) bool {
	if !p.Album.valid() || p.Album.ID != id || p.Revision != p.Album.Revision || p.Photos == nil || p.Faces == nil ||
		!q.matches(p.Offset, len(p.Photos), p.More, p.Revision) || len(p.Faces) > p.Album.FaceCount {
		return false
	}
	end := p.Offset + len(p.Photos)
	if end > p.Album.Count || p.More != (end < p.Album.Count) || len(p.Photos)-len(p.Faces) > p.Album.Count-p.Album.FaceCount {
		return false
	}
	photos := map[string]bool{}
	for _, ph := range p.Photos {
		if !ph.valid() || photos[ph.ID] {
			return false
		}
		photos[ph.ID] = true
	}
	if p.ManualPhotoIDs != nil {
		manual := map[string]bool{}
		for _, id := range *p.ManualPhotoIDs {
			if !photos[id] || manual[id] {
				return false
			}
			manual[id] = true
		}
	}
	for _, face := range p.Faces {
		if !face.valid() || !photos[face.PhotoID] {
			return false
		}
		delete(photos, face.PhotoID)
	}
	return true
}
