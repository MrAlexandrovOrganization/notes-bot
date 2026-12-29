package stash

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"
)

type TagSuggestions struct {
	Tags []string `json:"tags"`
}

// Preserve the exact wire version. Parsing into a float or rounding the time
// before forwarding can make an otherwise current edit fail or target a newer item.
type TagVersion struct {
	ID        string `json:"id"`
	UpdatedAt string `json:"updated_at"`
}

type TagUpdate struct {
	Items  []TagVersion `json:"items"`
	Add    []string     `json:"add"`
	Remove []string     `json:"remove"`
}

type ItemTags struct {
	TagVersion
	Tags []string `json:"tags"`
}

type TagResult struct {
	Items []ItemTags `json:"items"`
}

// time.Parse alone silently truncates fractions longer than nine digits.
var tagTimestamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)

func parseTagVersion(s string) (time.Time, bool) {
	if !tagTimestamp.MatchString(s) {
		return time.Time{}, false
	}
	stamp, err := time.Parse(time.RFC3339Nano, s)
	return stamp, err == nil && !stamp.IsZero()
}

// Mirror Stash ParseTag only for edits and suggestions. Stored tags may
// predate the rules, and the comma already separates search filters.
func parseTag(raw string) (label, key string) {
	if !utf8.ValidString(raw) || strings.ContainsRune(raw, utf8.RuneError) ||
		strings.ContainsFunc(raw, unicode.IsControl) || strings.Contains(raw, ",") {
		return "", ""
	}
	raw = strings.TrimPrefix(strings.TrimSpace(raw), "#")
	label = norm.NFC.String(strings.Join(strings.Fields(raw), " "))
	key = norm.NFC.String(strings.ToLower(label))
	if label == "" || strings.HasPrefix(label, "#") || utf8.RuneCountInString(label) > 48 || utf8.RuneCountInString(key) > 48 {
		return "", ""
	}
	return label, key
}

func (c *Client) TagSuggestions(ctx context.Context, prefix string) (TagSuggestions, error) {
	var reply TagSuggestions
	q := strings.TrimSpace(prefix)
	if (q == "" || q == "#") && !strings.ContainsFunc(prefix, unicode.IsControl) {
		q = ""
	} else {
		q, _ = parseTag(prefix)
		if q == "" {
			return TagSuggestions{}, ErrInvalid
		}
	}
	if err := c.read(ctx, "/items/tags?q="+url.QueryEscape(q), "", nil, &reply); err != nil {
		return TagSuggestions{}, err
	}
	if reply.Tags == nil || len(reply.Tags) > 50 {
		return TagSuggestions{}, ErrUnavailable
	}
	return reply, nil
}

func (req TagUpdate) versions() map[string]time.Time {
	if len(req.Items) < 1 || len(req.Items) > 128 || req.Add == nil || req.Remove == nil || len(req.Add) > 50 || len(req.Remove) > 50 || len(req.Add)+len(req.Remove) == 0 {
		return nil
	}
	versions := make(map[string]time.Time, len(req.Items))
	for _, item := range req.Items {
		stamp, ok := parseTagVersion(item.UpdatedAt)
		if !validID(item.ID) || item.ID == uuid.Nil.String() || !versions[item.ID].IsZero() || !ok {
			return nil
		}
		versions[item.ID] = stamp
	}
	seen := map[string]bool{}
	for _, tags := range [][]string{req.Add, req.Remove} {
		for _, raw := range tags {
			_, key := parseTag(raw)
			if key == "" || seen[key] {
				return nil
			}
			seen[key] = true
		}
	}
	return versions
}

func (c *Client) UpdateTags(ctx context.Context, req TagUpdate) (TagResult, error) {
	versions := req.versions()
	if versions == nil {
		return TagResult{}, ErrInvalid
	}
	body, err := json.Marshal(req)
	if err != nil || len(body) > 64<<10 {
		return TagResult{}, ErrInvalid
	}
	var reply TagResult
	if err := c.read(ctx, "/items/tags/update", "application/json", bytes.NewReader(body), &reply); err != nil {
		return TagResult{}, err
	}
	if len(reply.Items) != len(versions) {
		return TagResult{}, ErrUnavailable
	}
	for _, item := range reply.Items {
		previous, known := versions[item.ID]
		stamp, ok := parseTagVersion(item.UpdatedAt)
		if !known || !ok || stamp.Before(previous) || item.Tags == nil {
			return TagResult{}, ErrUnavailable
		}
		delete(versions, item.ID)
	}
	return reply, nil
}
