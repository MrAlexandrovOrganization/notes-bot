// Package galleryreview connects the single-owner mobile Notes service to
// Gallery's private review API. Gallery owns the decisions and their history.
package galleryreview

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/jpeg"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

var (
	ErrInvalid     = errors.New("invalid gallery review request")
	ErrUnavailable = errors.New("gallery review unavailable")
	ErrConflict    = errors.New("gallery review changed")
	ErrMissing     = errors.New("photo unavailable")
	digest         = regexp.MustCompile("^[0-9a-f]{64}$")
	cursorFormat   = regexp.MustCompile("^[0-9a-f]{64}:[0-9a-f]{64}:(people|places)$")
	tokenFormat    = regexp.MustCompile("^[a-zA-Z0-9_-]{32,128}$")
	hostname       = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9.-]{0,251}[a-zA-Z0-9]$")
)

type Client struct {
	base, host, token        string
	http                     *http.Client
	thumbnails, full         chan struct{}
	albumReads, previewReads readGroup
}

// New accepts only a fixed tailnet IPv4 endpoint, or loopback for local
// development. Tailscale encrypts the link. Never forward the service token
// through an environment proxy, to a redirect or to a client-supplied host.
func New(addr, host, token string) (*Client, error) {
	if addr == "" && host == "" && token == "" {
		return nil, nil
	}
	endpoint, err := netip.ParseAddrPort(addr)
	if err != nil || endpoint.Port() == 0 || !endpoint.Addr().IsLoopback() && !netip.MustParsePrefix("100.64.0.0/10").Contains(endpoint.Addr()) ||
		!hostname.MatchString(host) || !tokenFormat.MatchString(token) {
		return nil, ErrInvalid
	}
	return &Client{
		base: "http://" + endpoint.String() + "/api/notes/", host: host, token: token,
		// Gallery serializes full-size rendering. Keep its queue separate
		// and reserve at least one of the eight connections for metadata.
		thumbnails: make(chan struct{}, 6), full: make(chan struct{}, 1),
		http: &http.Client{Timeout: 24 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Transport: &http.Transport{MaxConnsPerHost: 8, MaxIdleConnsPerHost: 8, IdleConnTimeout: 60 * time.Second, MaxResponseHeaderBytes: 16 << 10}},
	}, nil
}

type Card struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Date     string   `json:"date"`
	Revision string   `json:"revision"`
	Tags     []string `json:"tags"`
}

type Page struct {
	Cards       []Card   `json:"cards"`
	Cursor      string   `json:"cursor"`
	More        bool     `json:"more"`
	Suggestions []string `json:"suggestions"`
}

type Action struct {
	Key      string   `json:"key"`
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Revision string   `json:"revision"`
	Op       string   `json:"op"`
	Value    string   `json:"value"`
	Target   string   `json:"target"`
	IDs      []string `json:"ids,omitzero"`
}

func question(s string) bool { return s == "people" || s == "places" }

func (c Card) valid() bool {
	if c.Date != "" {
		const format = "02-Jan-2006"
		d, err := time.Parse(format, c.Date)
		if err != nil || d.Format(format) != c.Date {
			return false
		}
	}
	return digest.MatchString(c.ID) && digest.MatchString(c.Revision) && question(c.Kind) && c.Tags != nil
}

func (c *Client) Cards(ctx context.Context, kind, cursor string, limit int) (Page, error) {
	if limit < 1 || limit > 101 || (!question(kind) && kind != "all") || cursor != "" && !cursorFormat.MatchString(cursor) {
		return Page{}, ErrInvalid
	}
	q := url.Values{"kind": {kind}, "limit": {strconv.Itoa(limit)}, "cursor": {cursor}}
	var page Page
	if err := c.json(ctx, "cards?"+q.Encode(), nil, &page); err != nil {
		return Page{}, err
	}
	if page.Cards == nil || len(page.Cards) > limit || page.More && (!cursorFormat.MatchString(page.Cursor) || page.Cursor == cursor) {
		return Page{}, ErrUnavailable
	}
	for _, card := range page.Cards {
		if !card.valid() || kind != "all" && card.Kind != kind {
			return Page{}, ErrUnavailable
		}
	}
	if page.Suggestions == nil {
		page.Suggestions = []string{}
	}
	return page, nil
}

func (c *Client) Card(ctx context.Context, id, kind string) (Card, error) {
	if !digest.MatchString(id) || !question(kind) {
		return Card{}, ErrInvalid
	}
	var card Card
	if err := c.json(ctx, "photos/"+id+"/card?kind="+kind, nil, &card); err != nil {
		return Card{}, err
	}
	if !card.valid() || card.ID != id || card.Kind != kind {
		return Card{}, ErrUnavailable
	}
	return card, nil
}

func validKey(key string) bool {
	id, err := uuid.Parse(key)
	return err == nil && id != uuid.Nil && id.String() == key
}

func (c *Client) Apply(ctx context.Context, a Action) error {
	if !validKey(a.Key) || !digest.MatchString(a.ID) || !digest.MatchString(a.Revision) || !question(a.Kind) {
		return ErrInvalid
	}
	if a.Op != "edit" && a.IDs != nil {
		return ErrInvalid
	}
	switch a.Op {
	case "edit", "answer":
		if !a.validAnswer() {
			return ErrInvalid
		}
	case "later":
		if a.Value != "" || a.Target != "" {
			return ErrInvalid
		}
	case "undo":
		if a.Value != "" || a.Target == a.Key || !validKey(a.Target) {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	// Gallery validates and normalizes tag labels for both the web and Notes.
	body, err := json.Marshal(a)
	if err != nil {
		return ErrInvalid
	}
	var reply struct {
		Stored bool `json:"stored"`
	}
	if err := c.json(ctx, "action", body, &reply); err != nil {
		return err
	}
	if !reply.Stored {
		return ErrUnavailable
	}
	return nil
}

func (c *Client) Preview(ctx context.Context, id, size string) ([]byte, error) {
	if !digest.MatchString(id) || size != "" && size != "small" {
		return nil, ErrInvalid
	}
	path := "photos/" + id + "/preview"
	slots := c.full
	if size == "small" {
		slots = c.thumbnails
		path += "?size=small"
	}
	return c.previewReads.read(ctx, path, func(ctx context.Context) ([]byte, error) {
		return c.preview(ctx, path, slots)
	})
}

func (c *Client) preview(ctx context.Context, path string, slots chan struct{}) ([]byte, error) {
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return nil, ErrUnavailable
	}
	if ctx.Err() != nil {
		return nil, ErrUnavailable
	}
	b, err := c.fetch(ctx, path, nil, 8<<20)
	if err != nil {
		return nil, err
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(b))
	if err != nil || cfg.Width > 2048 || cfg.Height > 2048 || cfg.Width < 1 || cfg.Height < 1 {
		return nil, ErrUnavailable
	}
	return b, nil
}

func (c *Client) json(ctx context.Context, path string, body []byte, out any) error {
	load := func(ctx context.Context) ([]byte, error) {
		return c.fetch(ctx, path, body, 2<<20)
	}
	var data []byte
	var err error
	if body == nil && (strings.HasPrefix(path, "albums?") || strings.HasPrefix(path, "albums/")) {
		data, err = c.albumReads.read(ctx, path, load)
	} else {
		// Invalidate even on an ambiguous transport failure: the write
		// could have succeeded in Gallery before its response was lost.
		if body != nil && path != "search" && path != "albums/preview" {
			defer c.albumReads.invalidate()
		}
		data, err = load(ctx)
	}
	if err != nil {
		return err
	}
	if json.Unmarshal(data, out) != nil {
		return ErrUnavailable
	}
	return nil
}

func (c *Client) fetch(ctx context.Context, path string, body []byte, limit int64) ([]byte, error) {
	method := http.MethodGet
	if body != nil {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, ErrUnavailable
	}
	req.Host = c.host
	if id := albumRequest(ctx).id; id != "" && (strings.HasPrefix(path, "albums?") || strings.HasPrefix(path, "albums/")) {
		req.Header.Set("X-Request-ID", id)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusConflict:
		return nil, ErrConflict
	case http.StatusNotFound:
		return nil, ErrMissing
	case http.StatusBadRequest:
		return nil, ErrInvalid
	default:
		return nil, ErrUnavailable
	}
	if res.ContentLength > limit {
		return nil, ErrUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, ErrUnavailable
	}
	return data, nil
}
