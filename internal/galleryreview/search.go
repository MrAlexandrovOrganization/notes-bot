package galleryreview

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

type SearchRequest struct {
	Category  string `json:"category,omitempty"`
	Query     string `json:"query"`
	SimilarID string `json:"similar_id"`
	Limit     int    `json:"limit"`
}

type SearchPage struct {
	Photos            []Photo `json:"photos"`
	SemanticAvailable bool    `json:"semantic_available"`
}

// Search only accepts text or a known photo ID. Never pass a mobile URL,
// headers, an arbitrary image or a query in a URL to the private service.
func (c *Client) Search(ctx context.Context, req SearchRequest) (SearchPage, error) {
	req.Query = strings.TrimSpace(req.Query)
	if req.Category != "" && (req.Query == "" || (req.Category != "people" && req.Category != "places" && req.Category != "tags")) {
		return SearchPage{}, ErrInvalid
	}
	if req.Limit == 0 {
		req.Limit = 36
	}
	if req.Limit < 1 || req.Limit > 60 || (req.Query == "") == (req.SimilarID == "") ||
		req.SimilarID != "" && !digest.MatchString(req.SimilarID) ||
		utf8.RuneCountInString(req.Query) > 300 || strings.IndexFunc(req.Query, unicode.IsControl) >= 0 {
		return SearchPage{}, ErrInvalid
	}
	data, err := json.Marshal(req)
	if err != nil {
		return SearchPage{}, ErrInvalid
	}
	var reply struct {
		Photos    []Photo `json:"photos"`
		Available *bool   `json:"semantic_available"`
	}
	if err = c.json(ctx, "search", data, &reply); err != nil {
		return SearchPage{}, err
	}
	if reply.Photos == nil || len(reply.Photos) > req.Limit || reply.Available == nil {
		return SearchPage{}, ErrUnavailable
	}
	seen := make(map[string]bool, len(reply.Photos))
	for _, photo := range reply.Photos {
		if !photo.valid() || photo.ID == req.SimilarID || seen[photo.ID] {
			return SearchPage{}, ErrUnavailable
		}
		seen[photo.ID] = true
	}
	return SearchPage{Photos: reply.Photos, SemanticAvailable: *reply.Available}, nil
}
