package galleryreview

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"
)

const MaxFaceMarksBytes = 64 << 10

type FaceMarks struct {
	RequestID albumText `json:"request_id,omitempty"`
	Op        string    `json:"op"`
	AlbumID   string    `json:"album_id"`
	Faces     []FaceRef `json:"faces"`
	PersonID  string    `json:"person_id,omitempty"`
	Label     string    `json:"label,omitempty"`
}

type FaceMove struct {
	Op      string    `json:"op"`
	AlbumID string    `json:"album_id,omitempty"`
	Faces   []FaceRef `json:"faces"`
}

type FaceResult struct {
	Faces []FaceRef `json:"faces"`
	Label *string   `json:"label,omitempty"`
}

func (c *Client) MarkFaces(ctx context.Context, req FaceMarks) (FaceResult, error) {
	limit, maxBytes := 12, 16<<10
	if req.RequestID != "" {
		if !validKey(string(req.RequestID)) {
			return FaceResult{}, ErrInvalid
		}
		limit, maxBytes = 128, MaxFaceMarksBytes
	}
	if !validKey(req.AlbumID) || len(req.Faces) < 1 || len(req.Faces) > limit {
		return FaceResult{}, ErrInvalid
	}
	switch req.Op {
	case "confirm":
		// Gallery normalizes free-text labels exactly as for the website.
		if (req.PersonID == "") == (req.Label == "") || req.PersonID != "" && !digest.MatchString(req.PersonID) ||
			req.Label != "" && (strings.TrimSpace(req.Label) == "" || strings.ContainsFunc(req.Label, unicode.IsControl) || strings.ContainsRune(req.Label, '\uFFFD')) {
			return FaceResult{}, ErrInvalid
		}
	case "reset":
		if req.PersonID != "" || req.Label != "" {
			return FaceResult{}, ErrInvalid
		}
	default:
		return FaceResult{}, ErrInvalid
	}
	photos := map[string]bool{}
	for _, f := range req.Faces {
		if photos[f.PhotoID] {
			return FaceResult{}, ErrInvalid
		}
		if f.AlbumID != req.AlbumID {
			return FaceResult{}, ErrConflict
		}
		photos[f.PhotoID] = true
	}
	body, err := json.Marshal(req)
	if err != nil || len(body) > maxBytes {
		return FaceResult{}, ErrInvalid
	}
	reply, err := c.faceAction(ctx, "albums/marks", body, req.Faces)
	if err != nil {
		return FaceResult{}, err
	}
	if reply.Label == nil || req.Op == "reset" && *reply.Label != "" || req.Op == "confirm" && !validCaption(*reply.Label) {
		return FaceResult{}, ErrUnavailable
	}
	for _, f := range reply.Faces {
		if (f.Revision == "") != (req.Op == "reset") {
			return FaceResult{}, ErrUnavailable
		}
	}
	return reply, nil
}

func (c *Client) MoveFaces(ctx context.Context, req FaceMove) (FaceResult, error) {
	validOp := req.Op == "split" && req.AlbumID == "" || req.Op == "move" && validKey(req.AlbumID)
	if !validOp || len(req.Faces) < 1 || len(req.Faces) > 128 {
		return FaceResult{}, ErrInvalid
	}
	body, err := json.Marshal(req)
	if err != nil || len(body) > 64<<10 {
		return FaceResult{}, ErrInvalid
	}
	reply, err := c.faceAction(ctx, "albums/move", body, req.Faces)
	if err != nil {
		return FaceResult{}, err
	}
	for i, f := range reply.Faces {
		if f.Revision != req.Faces[i].Revision || req.Op == "move" && f.AlbumID != req.AlbumID {
			return FaceResult{}, ErrUnavailable
		}
	}
	reply.Label = nil
	return reply, nil
}

func (c *Client) faceAction(ctx context.Context, path string, body []byte, refs []FaceRef) (FaceResult, error) {
	seen := map[string]bool{}
	for _, f := range refs {
		if !f.valid() || seen[f.Key] {
			return FaceResult{}, ErrInvalid
		}
		seen[f.Key] = true
	}
	var reply FaceResult
	if err := c.json(ctx, path, body, &reply); err != nil {
		return FaceResult{}, err
	}
	if len(reply.Faces) != len(refs) {
		return FaceResult{}, ErrUnavailable
	}
	for i, f := range reply.Faces {
		if !f.valid() || f.PhotoID != refs[i].PhotoID || f.Key != refs[i].Key {
			return FaceResult{}, ErrUnavailable
		}
	}
	return reply, nil
}
