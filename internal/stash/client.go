// Package stash reads the existing private Stash HTTP API used by stash-bot.
// It never stores originals, credentials or search results.
package stash

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	similarLimit = 50
	ImageLimit   = 16 << 20
)

var (
	ErrInvalid     = errors.New("invalid stash request")
	ErrUnavailable = errors.New("stash unavailable")
	ErrPending     = errors.New("stash index pending")
	singleRange    = regexp.MustCompile(`^bytes=([0-9]{1,19}-[0-9]{0,19}|-[0-9]{1,19})$`)
)

type Client struct {
	base  string
	http  *http.Client
	slots chan struct{}
}

// New pins the endpoint to a literal tailnet address (or loopback for tests).
// Do not send private content through an environment proxy or follow redirects.
func New(origin string) (*Client, error) {
	if origin == "" {
		return nil, nil
	}
	ep, err := netip.ParseAddrPort(strings.TrimPrefix(origin, "http://"))
	if err != nil || ep.Port() == 0 || origin != "http://"+ep.String() ||
		(!ep.Addr().IsLoopback() && !netip.MustParsePrefix("100.64.0.0/10").Contains(ep.Addr())) {
		return nil, ErrInvalid
	}
	return &Client{
		base: origin, slots: make(chan struct{}, 2),
		http: &http.Client{
			Timeout:       4 * time.Minute,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Transport: &http.Transport{
				MaxConnsPerHost: 8, MaxIdleConnsPerHost: 8, IdleConnTimeout: time.Minute,
				ResponseHeaderTimeout: 35 * time.Second, MaxResponseHeaderBytes: 16 << 10,
			},
		},
	}, nil
}

type Search struct {
	Query  string `json:"query"`
	Mode   string `json:"mode"`
	ItemID string `json:"item_id"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

// Item is an allowlist. Storage paths, Telegram identifiers, processing jobs
// and raw error messages must not cross the mobile boundary.
type Item struct {
	ID              string     `json:"id"`
	Type            string     `json:"type"`
	ContentType     string     `json:"content_type"`
	Size            int64      `json:"size"`
	Description     string     `json:"description"`
	OriginalCaption string     `json:"original_caption"`
	Tags            []string   `json:"tags"`
	Transcript      *string    `json:"transcript,omitempty"`
	AIDescription   *string    `json:"ai_description,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	SentAt          *time.Time `json:"sent_at,omitempty"`
	AlbumAt         *time.Time `json:"album_at,omitempty"`
	Indexed         *bool      `json:"indexed,omitempty"`
}

type Page struct {
	Items   []Item `json:"items"`
	Total   int    `json:"total"`
	Similar bool   `json:"similar"`
}

func validID(s string) bool {
	id, err := uuid.Parse(s)
	return err == nil && id.String() == s
}

// Match stash-bot's parseSearchQuery. Filtering and ranking happen in Stash
// before pagination, including when a text search falls back to /similar.
func (s Search) params() (url.Values, error) {
	if len(s.Query) > 2000 || s.Offset < 0 || s.Offset > 1000000 || s.Limit < 1 || s.Limit > 100 {
		return nil, ErrInvalid
	}
	p := url.Values{}
	if s.Mode == "item" {
		if !validID(s.ItemID) || s.Offset != 0 || s.Query != "" {
			return nil, ErrInvalid
		}
		p.Set("item", s.ItemID)
		return p, nil
	}
	if s.ItemID != "" || (s.Mode != "search" && s.Mode != "similar") {
		return nil, ErrInvalid
	}
	var text, include, exclude []string
	for _, word := range strings.Fields(s.Query) {
		if tag, ok := strings.CutPrefix(word, "-#"); ok {
			if tag != "" {
				exclude = append(exclude, tag)
			}
		} else if tag, ok := strings.CutPrefix(word, "#"); ok {
			if tag != "" {
				include = append(include, tag)
			}
		} else {
			text = append(text, word)
		}
	}
	if len(include) > 50 || len(exclude) > 50 || s.Mode == "similar" && (len(text) == 0 || s.Offset != 0) {
		return nil, ErrInvalid
	}
	if len(include) > 0 {
		p.Set("tags", strings.Join(include, ","))
	}
	if len(exclude) > 0 {
		p.Set("exclude_tags", strings.Join(exclude, ","))
	}
	if len(text) > 0 {
		p.Set("q", strings.Join(text, " "))
	}
	return p, nil
}

func (c *Client) Search(ctx context.Context, s Search) (Page, error) {
	p, err := s.params()
	if err != nil {
		return Page{}, err
	}
	if s.Mode == "search" {
		p.Set("limit", strconv.Itoa(s.Limit))
		p.Set("offset", strconv.Itoa(s.Offset))
		var page struct {
			Items []Item `json:"items"`
			Total *int   `json:"total"`
		}
		if err := c.read(ctx, "/items/page?"+p.Encode(), "", nil, &page); err != nil {
			return Page{}, err
		}
		if page.Items == nil || page.Total == nil || *page.Total < 0 || len(page.Items) != min(s.Limit, max(0, *page.Total-s.Offset)) {
			return Page{}, ErrUnavailable
		}
		if *page.Total > 0 || p.Get("q") == "" || s.Offset != 0 {
			return normalize(page.Items, *page.Total, false)
		}
		p.Del("offset")
	}
	p.Set("limit", strconv.Itoa(similarLimit))
	var items []Item
	if err := c.read(ctx, "/similar?"+p.Encode(), "", nil, &items); err != nil {
		return Page{}, err
	}
	if s.ItemID != "" {
		items = slices.DeleteFunc(items, func(i Item) bool { return i.ID == s.ItemID })
	}
	return normalize(items, len(items), true)
}

func normalize(items []Item, total int, similar bool) (Page, error) {
	if similar && total > similarLimit {
		return Page{}, ErrUnavailable
	}
	if items == nil {
		return Page{}, ErrUnavailable
	}
	for i := range items {
		if !validID(items[i].ID) || items[i].CreatedAt.IsZero() || items[i].UpdatedAt.IsZero() {
			return Page{}, ErrUnavailable
		}
		if items[i].Tags == nil {
			items[i].Tags = []string{}
		}
	}
	return Page{Items: items, Total: total, Similar: similar}, nil
}

func (c *Client) Image(ctx context.Context, image io.Reader) (Page, error) {
	// Stream the bounded request between the multipart prefix and suffix.
	var envelope bytes.Buffer
	m := multipart.NewWriter(&envelope)
	if err := m.WriteField("limit", strconv.Itoa(similarLimit)); err != nil {
		return Page{}, ErrUnavailable
	}
	if _, err := m.CreateFormFile("image", "query.jpg"); err != nil {
		return Page{}, ErrUnavailable
	}
	at := envelope.Len()
	if err := m.Close(); err != nil {
		return Page{}, ErrUnavailable
	}
	body := io.MultiReader(bytes.NewReader(envelope.Bytes()[:at]), image, bytes.NewReader(envelope.Bytes()[at:]))
	var items []Item
	if err := c.read(ctx, "/similar", m.FormDataContentType(), body, &items); err != nil {
		return Page{}, err
	}
	return normalize(items, len(items), true)
}

func (c *Client) read(ctx context.Context, path, contentType string, body io.Reader, out any) error {
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-ctx.Done():
		return ErrUnavailable
	}
	method := http.MethodGet
	if body != nil {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return ErrUnavailable
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return ErrUnavailable
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusConflict:
		return ErrPending
	case http.StatusBadRequest:
		return ErrInvalid
	case http.StatusOK:
		const maxResponse = 8 << 20
		data, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
		if err == nil && len(data) <= maxResponse && json.Unmarshal(data, out) == nil {
			return nil
		}
	}
	return ErrUnavailable
}

// Open constructs a fresh request, including only a validated single range.
// The caller owns the returned response body.
func (c *Client) Open(ctx context.Context, id string, preview, head bool, byteRange string) (*http.Response, error) {
	if !validID(id) || byteRange != "" && (preview || !singleRange.MatchString(byteRange)) {
		return nil, ErrInvalid
	}
	suffix := "/file"
	if preview {
		suffix = "/preview"
	}
	method := http.MethodGet
	if head {
		method = http.MethodHead
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/items/"+id+suffix, nil)
	if err != nil {
		return nil, ErrUnavailable
	}
	req.Header.Set("Accept-Encoding", "identity")
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}
	return c.http.Do(req)
}
