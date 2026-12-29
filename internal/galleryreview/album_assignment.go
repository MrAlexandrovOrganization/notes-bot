package galleryreview

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"notes-bot/internal/diaryreview"
	"notes-bot/internal/personcard"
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
	RequestID          string     `json:"request_id"`
	Albums             []AlbumRef `json:"albums"`
	PersonID           albumText  `json:"person_id,omitempty"`
	Label              albumText  `json:"label,omitempty"`
	ReplacePersonID    albumText  `json:"replace_person_id,omitempty"`
	CreatePersonName   albumText  `json:"create_person_name,omitempty"`
	Destination        *AlbumRef  `json:"destination,omitempty"`
	SuggestionRevision albumText  `json:"suggestion_revision,omitempty"`
}

// Gallery may prove that another request already bound this exact source.
// Keep only the public identifiers needed by the original mobile intent.
type AlbumReceipt struct {
	RequestID      string `json:"request_id"`
	SourceID       string `json:"source_id"`
	SourceRevision string `json:"source_revision"`
	PersonID       string `json:"person_id"`
}

type AlbumResult struct {
	Receipt   *AlbumReceipt `json:"receipt,omitempty"`
	AlbumID   string        `json:"album_id"`
	Count     int           `json:"count"`
	Confirmed *int          `json:"confirmed"`
	Unchanged *bool         `json:"unchanged,omitempty"`
}

type AlbumPreview struct {
	Count          *int   `json:"count"`
	ExistingCount  *int   `json:"existing_count"`
	DuplicateCount *int   `json:"duplicate_count"`
	Confirmed      *int   `json:"confirmed"`
	AlbumID        string `json:"album_id,omitempty"`
	Revision       string `json:"revision,omitempty"`
}

func (ref AlbumRef) valid() bool {
	return validKey(ref.ID) && digest.MatchString(ref.Revision)
}

func validCardName(name string) bool {
	return validDirectoryName(name) && personcard.ValidName(name) && !strings.ContainsRune(name, '\uFFFD')
}

// ValidPersonCreation shares the constraints applied to new cards in album assignments.
func ValidPersonCreation(requestID, name string) bool {
	return validKey(requestID) && validCardName(name)
}

func (req AlbumAssignment) Validate() error {
	if req.SuggestionRevision != "" {
		return ErrInvalid
	}
	return req.validateFields()
}

func (req AlbumAssignment) validateFields() error {
	if !validKey(req.RequestID) || len(req.Albums) < 1 || len(req.Albums) > 60 {
		return ErrInvalid
	}
	if req.Destination != nil && (req.PersonID == "" || !req.Destination.valid()) {
		return ErrInvalid
	}
	if req.ReplacePersonID != "" && (len(req.Albums) != 1 || req.PersonID == "" && req.CreatePersonName == "" ||
		req.PersonID == req.ReplacePersonID || !digest.MatchString(string(req.ReplacePersonID))) {
		return ErrInvalid
	}
	switch {
	case req.CreatePersonName != "":
		name := string(req.CreatePersonName)
		if req.PersonID != "" || req.Label != "" || !validCardName(name) {
			return ErrInvalid
		}
	case req.PersonID != "":
		if req.Label != "" || !digest.MatchString(string(req.PersonID)) {
			return ErrInvalid
		}
	case req.Label != "":
		if !validCaption(string(req.Label)) || strings.ContainsRune(string(req.Label), '\uFFFD') {
			return ErrInvalid
		}
	case len(req.Albums) < 2:
		return ErrInvalid
	}
	seen := map[string]bool{}
	for _, album := range req.Albums {
		if !album.valid() || seen[album.ID] {
			return ErrInvalid
		}
		seen[album.ID] = true
	}
	return nil
}

// Gallery counts distinct photos across the selected albums and any existing
// destination. Neither pending faces nor overlapping photos imply an error.
func (c *Client) PreviewAlbums(ctx context.Context, req AlbumAssignment) (AlbumPreview, error) {
	if req.Validate() != nil || req.Destination != nil {
		return AlbumPreview{}, ErrInvalid
	}
	body, err := json.Marshal(req)
	if err != nil {
		return AlbumPreview{}, ErrInvalid
	}
	var reply AlbumPreview
	if err := c.json(ctx, "albums/preview", body, &reply); err != nil {
		return AlbumPreview{}, err
	}
	if reply.Count == nil || reply.Confirmed == nil || *reply.Confirmed < 0 || *reply.Confirmed > *reply.Count ||
		reply.ExistingCount == nil || *reply.ExistingCount < 0 || reply.DuplicateCount == nil || *reply.DuplicateCount < 0 {
		return AlbumPreview{}, ErrUnavailable
	}
	if reply.AlbumID != "" || reply.Revision != "" || *reply.ExistingCount > 0 {
		if !validKey(reply.AlbumID) || !digest.MatchString(reply.Revision) {
			return AlbumPreview{}, ErrUnavailable
		}
	}
	return reply, nil
}

// Publish the complete live directory before using the newly created card.
// Only the service-to-service directory contains a raw Notes UUID.
func (c *Client) AssignCreatedPerson(ctx context.Context, req AlbumAssignment, directory diaryreview.People, id string) (AlbumResult, error) {
	if req.Validate() != nil || req.CreatePersonName == "" || !validKey(id) {
		return AlbumResult{}, ErrInvalid
	}
	if err := c.PublishCreatedPerson(ctx, directory, id, string(req.CreatePersonName)); err != nil {
		return AlbumResult{}, err
	}
	// Match Gallery's person alias domain. Never resolve a card by its label.
	mac := hmac.New(sha256.New, []byte(c.token))
	mac.Write([]byte("person\x00" + id))
	req.PersonID = albumText(hex.EncodeToString(mac.Sum(nil)))
	req.CreatePersonName = ""
	return c.AssignAlbums(ctx, req)
}

// Preserve the client's request ID and snapshot revisions on retries. Only
// Gallery has the complete membership and can commit all albums atomically.
func (c *Client) AssignAlbums(ctx context.Context, req AlbumAssignment) (AlbumResult, error) {
	if req.Validate() != nil || req.CreatePersonName != "" {
		return AlbumResult{}, ErrInvalid
	}
	return c.assignAlbums(ctx, "albums/assign", req)
}

// QuickAssignAlbum never creates a card, replaces a person or falls back to
// the regular assignment endpoint. Gallery owns the atomic eligibility check.
func (c *Client) QuickAssignAlbum(ctx context.Context, req AlbumAssignment) (AlbumResult, error) {
	if req.validateFields() != nil || len(req.Albums) != 1 || req.PersonID == "" || req.ReplacePersonID != "" ||
		req.SuggestionRevision != "" && !digest.MatchString(string(req.SuggestionRevision)) {
		return AlbumResult{}, ErrInvalid
	}
	return c.assignAlbums(ctx, "albums/quick-assign", req)
}

func (r AlbumResult) validReceipt(req AlbumAssignment) bool {
	// Only quick-assign accepts a suggestion revision. Plain assignments
	// retain their legacy unchanged response, without proof of a prior bind.
	if req.SuggestionRevision == "" {
		return r.Receipt == nil
	}
	if r.Unchanged == nil || !*r.Unchanged {
		return r.Receipt == nil
	}
	if r.Receipt == nil || len(req.Albums) != 1 || r.Confirmed == nil || *r.Confirmed < 1 ||
		r.AlbumID == req.Albums[0].ID || req.Destination != nil && r.AlbumID != req.Destination.ID {
		return false
	}
	return r.Receipt.RequestID == req.RequestID && r.Receipt.SourceID == req.Albums[0].ID &&
		r.Receipt.SourceRevision == req.Albums[0].Revision && r.Receipt.PersonID == string(req.PersonID)
}

func (c *Client) assignAlbums(ctx context.Context, path string, req AlbumAssignment) (AlbumResult, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return AlbumResult{}, ErrInvalid
	}
	var reply AlbumResult
	if err := c.json(ctx, path, body, &reply); err != nil {
		return AlbumResult{}, err
	}
	if !validKey(reply.AlbumID) || reply.Count < 1 || reply.Confirmed == nil || *reply.Confirmed < 0 || *reply.Confirmed > reply.Count ||
		!reply.validReceipt(req) {
		return AlbumResult{}, ErrUnavailable
	}
	return reply, nil
}
