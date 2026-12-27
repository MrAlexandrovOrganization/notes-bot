package galleryreview

import "context"

type AlbumSuggestion struct {
	// Older Gallery releases omit this in details. Queue entries always require it.
	SuggestionRevision *string `json:"suggestion_revision,omitempty"`
	PersonID           string  `json:"person_id"`
	MatchedPhotos      int     `json:"matched_photos"`
	ReferencePhotos    int     `json:"reference_photos"`
	Confidence         string  `json:"confidence"`
}

type AlbumSuggestions struct {
	AlbumID     string            `json:"album_id"`
	Revision    string            `json:"revision"`
	Total       *int              `json:"total"`
	Suggestions []AlbumSuggestion `json:"suggestions"`
}

func (s AlbumSuggestion) validForCount(count int, singletons bool) bool {
	return (count >= 2 || singletons && count == 1) &&
		(s.SuggestionRevision == nil || digest.MatchString(*s.SuggestionRevision)) &&
		digest.MatchString(s.PersonID) && s.MatchedPhotos == count && s.ReferencePhotos >= 2 &&
		(s.Confidence == "strong" || s.Confidence == "possible")
}

// Only return a suggestion for the exact snapshot the owner is viewing.
// Display names belong to the directory, never to the matching response.
func (c *Client) Suggestions(ctx context.Context, ref AlbumRef, singletons bool) (AlbumSuggestions, error) {
	if !ref.valid() {
		return AlbumSuggestions{}, ErrInvalid
	}
	path := "albums/" + ref.ID + "/suggestions?revision=" + ref.Revision
	if singletons {
		path += "&singletons=1"
	}
	var reply AlbumSuggestions
	if err := c.json(ctx, path, nil, &reply); err != nil {
		return AlbumSuggestions{}, err
	}
	if reply.AlbumID != ref.ID || reply.Revision != ref.Revision || reply.Total == nil || *reply.Total < 0 ||
		reply.Suggestions == nil || len(reply.Suggestions) > 1 {
		return AlbumSuggestions{}, ErrUnavailable
	}
	for _, s := range reply.Suggestions {
		if !s.validForCount(*reply.Total, singletons) {
			return AlbumSuggestions{}, ErrUnavailable
		}
	}
	return reply, nil
}
