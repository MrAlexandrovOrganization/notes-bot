package stash

import (
	"context"
	"net/url"
	"strconv"
)

type TimelineRequest struct {
	Limit  int    `json:"limit"`
	Cursor string `json:"cursor"`
}

type TimelinePage struct {
	Page
	NextCursor string `json:"next_cursor"`
}

// Timeline preserves Stash's order, including albums spanning page boundaries.
// A missing next_cursor is not an end marker: an older Stash might still
// dispatch /items/timeline to the handler for a single item.
func (c *Client) Timeline(ctx context.Context, req TimelineRequest) (TimelinePage, error) {
	if req.Limit < 1 || req.Limit > 100 || req.Cursor != "" && !validID(req.Cursor) {
		return TimelinePage{}, ErrInvalid
	}
	query := url.Values{"limit": {strconv.Itoa(req.Limit)}}
	if req.Cursor != "" {
		query.Set("cursor", req.Cursor)
	}
	var result struct {
		Items      []Item  `json:"items"`
		Total      *int    `json:"total"`
		NextCursor *string `json:"next_cursor"`
	}
	if err := c.read(ctx, "/items/timeline?"+query.Encode(), "", nil, &result); err != nil {
		return TimelinePage{}, err
	}
	if result.Total == nil || result.NextCursor == nil || len(result.Items) > req.Limit {
		return TimelinePage{}, ErrUnavailable
	}

	total, next, n := *result.Total, *result.NextCursor, len(result.Items)
	if req.Cursor == "" && (n != min(req.Limit, total) || next == "" && total > n) {
		return TimelinePage{}, ErrUnavailable
	}
	if next != "" && (n != req.Limit || next != result.Items[n-1].ID) {
		return TimelinePage{}, ErrUnavailable
	}
	// The anchor is exclusive. Reject a looping or duplicate page instead
	// of poisoning the device cache with an apparently successful response.
	seen := make(map[string]bool, n+1)
	if req.Cursor != "" {
		seen[req.Cursor] = true
	}
	for _, item := range result.Items {
		if seen[item.ID] || item.Indexed == nil {
			return TimelinePage{}, ErrUnavailable
		}
		seen[item.ID] = true
	}
	if total < len(seen) || next != "" && total == len(seen) {
		return TimelinePage{}, ErrUnavailable
	}
	page, err := normalize(result.Items, total, false)
	if err != nil {
		return TimelinePage{}, err
	}
	return TimelinePage{Page: page, NextCursor: next}, nil
}
