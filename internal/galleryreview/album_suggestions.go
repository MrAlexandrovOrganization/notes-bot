package galleryreview

import "context"

type AlbumSuggestion struct {
	PersonID        string `json:"person_id"`
	MatchedPhotos   int    `json:"matched_photos"`
	ReferencePhotos int    `json:"reference_photos"`
	Confidence      string `json:"confidence"`
}

type AlbumSuggestions struct {
	AlbumID     string            `json:"album_id"`
	Revision    string            `json:"revision"`
	Total       *int              `json:"total"`
	Suggestions []AlbumSuggestion `json:"suggestions"`
}

// Only return a suggestion for the exact snapshot the owner is viewing.
// Display names belong to the directory, never to the matching response.
func (c *Client) Suggestions(ctx context.Context, ref AlbumRef) (AlbumSuggestions, error) {
	if !ref.valid() {
		return AlbumSuggestions{}, ErrInvalid
	}
	path := "albums/" + ref.ID + "/suggestions?revision=" + ref.Revision
	var reply AlbumSuggestions
	if err := c.json(ctx, path, nil, &reply); err != nil {
		return AlbumSuggestions{}, err
	}
	if reply.AlbumID != ref.ID || reply.Revision != ref.Revision || reply.Total == nil || *reply.Total < 0 ||
		reply.Suggestions == nil || len(reply.Suggestions) > 1 {
		return AlbumSuggestions{}, ErrUnavailable
	}
	for _, s := range reply.Suggestions {
		if !digest.MatchString(s.PersonID) || *reply.Total < 2 || s.MatchedPhotos != *reply.Total ||
			s.ReferencePhotos < 2 || s.Confidence != "strong" && s.Confidence != "possible" {
			return AlbumSuggestions{}, ErrUnavailable
		}
	}
	return reply, nil
}
