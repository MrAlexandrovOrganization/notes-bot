package galleryreview

import (
	"context"
	"encoding/json"
	"strings"
)

// An omitted field can select a different operation, including a merge or a
// legacy write without a request ID. Reject explicit null and empty values.
type albumText string

func (v *albumText) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil || s == "" {
		return ErrInvalid
	}
	*v = albumText(s)
	return nil
}

type AlbumRef struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
}

type AlbumAssignment struct {
	RequestID       string     `json:"request_id"`
	Albums          []AlbumRef `json:"albums"`
	PersonID        albumText  `json:"person_id,omitempty"`
	Label           albumText  `json:"label,omitempty"`
	ReplacePersonID albumText  `json:"replace_person_id,omitempty"`
}

type AlbumResult struct {
	AlbumID   string `json:"album_id"`
	Count     int    `json:"count"`
	Confirmed *int   `json:"confirmed"`
	Unchanged *bool  `json:"unchanged,omitempty"`
}

// Preserve the client's request ID and snapshot revisions on retries. Only
// Gallery has the complete membership and can commit all albums atomically.
func (c *Client) AssignAlbums(ctx context.Context, req AlbumAssignment) (AlbumResult, error) {
	if !validKey(req.RequestID) || len(req.Albums) < 1 || len(req.Albums) > 60 {
		return AlbumResult{}, ErrInvalid
	}
	if req.ReplacePersonID != "" && (len(req.Albums) != 1 || req.PersonID == "" ||
		req.PersonID == req.ReplacePersonID || !digest.MatchString(string(req.ReplacePersonID))) {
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
