package galleryreview

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

type TopicSuggestions struct {
	Tags []string `json:"tags"`
}

type UpdateTags struct {
	RequestID string          `json:"request_id"`
	Photos    []PhotoRevision `json:"photos"`
	Add       []string        `json:"add"`
	Remove    []string        `json:"remove"`
}

type PhotoTopics struct {
	ID          string   `json:"id"`
	TopicTags   []string `json:"topic_tags"`
	TagRevision string   `json:"tag_revision"`
}

type UpdatedTags struct {
	Count  int           `json:"count"`
	Photos []PhotoTopics `json:"photos"`
}

// Same label and identity rules as Gallery's ParseTag. Never fold the display label.
func parseTopic(value string) (label, key string) {
	if !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl) {
		return "", ""
	}
	value = strings.TrimPrefix(strings.TrimSpace(value), "#")
	label = norm.NFC.String(strings.Join(strings.Fields(value), " "))
	key = norm.NFC.String(strings.ToLower(label))
	if label == "" || strings.HasPrefix(label, "#") || utf8.RuneCountInString(label) > 48 || utf8.RuneCountInString(key) > 48 {
		return "", ""
	}
	return label, key
}

func validTopicTags(tags []string) bool {
	seen := make(map[string]bool, len(tags))
	for _, tag := range tags {
		label, key := parseTopic(tag)
		if key == "" || label != tag || seen[key] {
			return false
		}
		seen[key] = true
	}
	return tags != nil
}

func (c *Client) TopicSuggestions(ctx context.Context, prefix string) (TopicSuggestions, error) {
	if strings.ContainsRune(prefix, utf8.RuneError) || strings.ContainsFunc(prefix, unicode.IsControl) {
		return TopicSuggestions{}, ErrInvalid
	}
	q := strings.TrimSpace(prefix)
	if q == "#" {
		q = ""
	}
	if q != "" {
		q, _ = parseTopic(q)
		if q == "" {
			return TopicSuggestions{}, ErrInvalid
		}
	}
	var reply TopicSuggestions
	if err := c.json(ctx, "tags?q="+url.QueryEscape(q), nil, &reply); err != nil {
		return TopicSuggestions{}, err
	}
	if len(reply.Tags) > 50 || !validTopicTags(reply.Tags) {
		return TopicSuggestions{}, ErrUnavailable
	}
	return reply, nil
}

func normalizeTopics(tags []string, seen map[string]bool) []string {
	if tags == nil || len(tags) > 50 {
		return nil
	}
	labels := make([]string, len(tags))
	for i, tag := range tags {
		label, key := parseTopic(tag)
		if key == "" || strings.ContainsRune(tag, utf8.RuneError) || seen[key] {
			return nil
		}
		labels[i] = label
		seen[key] = true
	}
	return labels
}

func (c *Client) UpdateTags(ctx context.Context, req UpdateTags) (UpdatedTags, error) {
	ids := photoBatchIDs(req.RequestID, req.Photos)
	seen := make(map[string]bool)
	req.Add = normalizeTopics(req.Add, seen)
	req.Remove = normalizeTopics(req.Remove, seen)
	if ids == nil || req.Add == nil || req.Remove == nil || len(seen) == 0 {
		return UpdatedTags{}, ErrInvalid
	}
	body, err := json.Marshal(req)
	if err != nil {
		return UpdatedTags{}, ErrInvalid
	}
	var reply UpdatedTags
	if err := c.json(ctx, "tags/update", body, &reply); err != nil {
		return UpdatedTags{}, err
	}
	// A replay may return newer state. Validate the entire ID set, not the
	// current labels against the original delta.
	if reply.Count != len(ids) || len(reply.Photos) != len(ids) {
		return UpdatedTags{}, ErrUnavailable
	}
	for _, p := range reply.Photos {
		if !ids[p.ID] || !digest.MatchString(p.TagRevision) || !validTopicTags(p.TopicTags) {
			return UpdatedTags{}, ErrUnavailable
		}
		delete(ids, p.ID)
	}
	return reply, nil
}
