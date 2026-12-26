package galleryreview

import (
	"context"
	"encoding/json"
	"strings"
)

// An omitted choice merges albums without naming them. Reject explicit null
// and empty values rather than accidentally turning a failed choice into a merge.
type albumChoice string

func (v *albumChoice) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil || s == "" {
		return ErrInvalid
	}
	*v = albumChoice(s)
	return nil
}

type AlbumRef struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
}

type AlbumAssignment struct {
	RequestID string      `json:"request_id"`
	Albums    []AlbumRef  `json:"albums"`
	PersonID  albumChoice `json:"person_id,omitempty"`
	Label     albumChoice `json:"label,omitempty"`
}

type AlbumResult struct {
	AlbumID   string `json:"album_id"`
	Count     int    `json:"count"`
	Confirmed *int   `json:"confirmed"`
}

// Preserve the client's request ID and snapshot revisions on retries. Only
// Gallery has the complete membership and can commit all albums atomically.
func (c *Client) AssignAlbums(ctx context.Context, req AlbumAssignment) (AlbumResult, error) {
	if !validKey(req.RequestID) || len(req.Albums) < 1 || len(req.Albums) > 60 {
		return AlbumResult{}, ErrInvalid
	}
	switch {
	case req.PersonID != "":
		if req.Label != "" || !digest.MatchString(string(req.PersonID)) {
			return AlbumResult{}, ErrInvalid
		}
	case req.Label != "":
		if !validCaption(string(req.Label)) || strings.ContainsRune(string(req.Label), '\uFFFD') {
			return AlbumResult{}, ErrInvalid
		}
	case len(req.Albums) < 2:
		return AlbumResult{}, ErrInvalid
	}
	seen := map[string]bool{}
	for _, album := range req.Albums {
		if !validKey(album.ID) || !digest.MatchString(album.Revision) || seen[album.ID] {
			return AlbumResult{}, ErrInvalid
		}
		seen[album.ID] = true
	}
	body, err := json.Marshal(req)
	if err != nil {
		return AlbumResult{}, ErrInvalid
	}
	var reply AlbumResult
	if err := c.json(ctx, "albums/assign", body, &reply); err != nil {
		return AlbumResult{}, err
	}
	if !validKey(reply.AlbumID) || reply.Count < 1 || reply.Confirmed == nil || *reply.Confirmed < 0 || *reply.Confirmed > reply.Count {
		return AlbumResult{}, ErrUnavailable
	}
	return reply, nil
}
