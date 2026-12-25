package galleryreview

import (
	"context"
	"encoding/json"

	"notes-bot/internal/diaryreview"
)

// Gallery emits only live, Notes-owned people selections, excluding places
// and manually pinned tags. No photo IDs or general tag lists are needed.
func (c *Client) People(ctx context.Context) ([]diaryreview.PersonLink, error) {
	var response struct {
		Links []diaryreview.PersonLink `json:"links"`
	}
	if err := c.json(ctx, "people/links", nil, &response); err != nil {
		return nil, err
	}
	for _, l := range response.Links {
		if !validKey(l.Key) || l.Ordinal < 0 || l.Ordinal >= 50 || l.Name == "" || l.PersonID != "" && !validKey(l.PersonID) {
			return nil, ErrUnavailable
		}
	}
	return response.Links, nil
}

func (c *Client) RenamePerson(ctx context.Context, r diaryreview.Rename) error {
	body, err := json.Marshal(struct {
		Key     string `json:"key"`
		Ordinal int    `json:"ordinal"`
		From    string `json:"from"`
		To      string `json:"to"`
	}{r.Key, r.Ordinal, r.Name, r.To})
	if err != nil {
		return err
	}
	var reply struct {
		Renamed *bool `json:"renamed"`
	}
	if err := c.json(ctx, "people/rename", body, &reply); err != nil {
		return err
	}
	if reply.Renamed == nil {
		return ErrUnavailable
	}
	return nil
}
