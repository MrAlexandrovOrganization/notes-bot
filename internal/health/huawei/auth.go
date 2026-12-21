// Package huawei is a single-owner, read-only client for Health Service Kit v2.
package huawei

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	authURL     = "https://oauth-login.cloud.huawei.com/oauth2/v3/authorize"
	tokenURL    = "https://oauth-login.cloud.huawei.com/oauth2/v3/token"
	scopePrefix = "https://www.huawei.com/healthkit/"
)

var (
	errPrivate  = errors.New("huawei requires a private directory (0700) and valid private files (0600)")
	errOAuth    = errors.New("huawei authorization failed or expired")
	errResponse = errors.New("invalid or oversized Huawei response")
	errNetwork  = errors.New("huawei service unavailable")
)

type config struct {
	ID       string   `json:"client_id"`
	Secret   string   `json:"client_secret"`
	Redirect string   `json:"redirect_uri"`
	Scopes   []string `json:"scopes"`
	Days     int      `json:"history_days"`
}

type credentials struct {
	ClientID string    `json:"client_id"`
	Access   string    `json:"access_token"`
	Refresh  string    `json:"refresh_token"`
	Expires  time.Time `json:"expires_at"`
	Scope    string    `json:"scope"`
}

type client struct {
	dir   string
	cfg   config
	token credentials
	http  *http.Client
}

func openClient(dir string) (*client, error) {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return nil, errPrivate
	}
	c := &client{dir: dir, http: &http.Client{
		Timeout:       30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	if c.read("client.json", &c.cfg) != nil || c.cfg.ID == "" || c.cfg.Secret == "" || len(c.cfg.Scopes) == 0 || c.cfg.Days < 0 || c.cfg.Days > 3650 {
		return nil, errPrivate
	}
	if c.cfg.Days == 0 {
		c.cfg.Days = 365
	}
	seen := make(map[string]bool)
	for _, scope := range c.cfg.Scopes {
		if _, ok := streams[scope]; !ok || seen[scope] {
			return nil, errPrivate
		}
		seen[scope] = true
	}
	u, err := url.Parse(c.cfg.Redirect)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery ||
		(u.Scheme != "https" && (u.Scheme != "http" || u.Hostname() != "127.0.0.1")) {
		return nil, errPrivate
	}
	return c, nil
}

func (c *client) read(name string, dest any) error {
	path := filepath.Join(c.dir, name)
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > 128<<10 {
		return errPrivate
	}
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, dest) != nil {
		return errPrivate
	}
	return nil
}

// Preserve the previous file until the new token or checkpoint is flushed.
func (c *client) write(name string, v any) error {
	f, err := os.CreateTemp(c.dir, ".pending-")
	if err != nil {
		return errPrivate
	}
	defer os.Remove(f.Name())
	if json.NewEncoder(f).Encode(v) != nil || f.Sync() != nil {
		_ = f.Close()
		return errPrivate
	}
	if f.Close() != nil || os.Rename(f.Name(), filepath.Join(c.dir, name)) != nil {
		return errPrivate
	}
	return nil
}

// Authorize is only called from an interactive terminal with echo disabled.
// The callback URL contains a single-use authorization code and must not be logged.
func Authorize(ctx context.Context, dir string, input io.Reader, output io.Writer) error {
	c, err := openClient(dir)
	if err != nil {
		return err
	}
	return c.authorize(ctx, input, output)
}

func (c *client) authorize(ctx context.Context, input io.Reader, output io.Writer) error {
	state := rand.Text()
	scopes := []string{"openid"}
	for _, s := range c.cfg.Scopes {
		scopes = append(scopes, scopePrefix+s)
	}
	values := url.Values{
		"response_type": {"code"}, "client_id": {c.cfg.ID}, "access_type": {"offline"},
		"redirect_uri": {c.cfg.Redirect}, "state": {state}, "scope": {strings.Join(scopes, " ")},
	}
	if _, err := fmt.Fprintf(output, "Откройте ссылку и подтвердите чтение данных Huawei Health.\n%s?%s\nВставьте полный адрес страницы возврата и нажмите Enter.\n", authURL, values.Encode()); err != nil {
		return errOAuth
	}
	line := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(input)
		if scanner.Scan() {
			line <- scanner.Text()
		} else {
			line <- ""
		}
	}()
	var raw string
	select {
	case <-ctx.Done():
		return errOAuth
	case <-time.After(10 * time.Minute):
		return errOAuth
	case raw = <-line:
	}
	code, err := callback(strings.TrimSpace(raw), c.cfg.Redirect, state)
	if err != nil {
		return err
	}
	return c.exchange(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {c.cfg.Redirect}})
}

func callback(raw, redirect, state string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Fragment != "" || u.User != nil {
		return "", errOAuth
	}
	query, err := url.ParseQuery(u.RawQuery)
	u.RawQuery = ""
	if err != nil || u.String() != redirect || query.Has("error") || len(query["state"]) != 1 || len(query["code"]) != 1 ||
		query.Get("code") == "" || subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(state)) != 1 {
		return "", errOAuth
	}
	return query.Get("code"), nil
}

func (c *client) exchange(ctx context.Context, form url.Values) error {
	form.Set("client_id", c.cfg.ID)
	form.Set("client_secret", c.cfg.Secret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return errOAuth
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := c.http.Do(req)
	if err != nil {
		return errNetwork
	}
	defer res.Body.Close()
	if res.StatusCode >= 500 || res.StatusCode == 429 {
		return errNetwork
	}
	var v struct {
		Access   string `json:"access_token"`
		Refresh  string `json:"refresh_token"`
		Scope    string `json:"scope"`
		Lifetime int64  `json:"expires_in"`
	}
	if res.StatusCode != http.StatusOK || decode(res.Body, 64<<10, &v) != nil || v.Access == "" || v.Lifetime < 1 || v.Lifetime > 86400*365 {
		return errOAuth
	}
	if v.Refresh == "" && form.Get("grant_type") == "refresh_token" {
		v.Refresh = c.token.Refresh
	}
	if v.Refresh == "" {
		return errOAuth
	}
	if v.Scope == "" {
		v.Scope = c.token.Scope
	}
	next := credentials{ClientID: c.cfg.ID, Access: v.Access, Refresh: v.Refresh, Scope: v.Scope, Expires: time.Now().UTC().Add(time.Duration(v.Lifetime) * time.Second)}
	if err := c.write("token.json", next); err != nil {
		return err
	}
	c.token = next
	return nil
}

func (c *client) refresh(ctx context.Context) error {
	return c.exchange(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {c.token.Refresh}})
}

func decode(input io.Reader, limit int64, dest any) error {
	data, err := io.ReadAll(io.LimitReader(input, limit+1))
	if err != nil || int64(len(data)) > limit || json.Unmarshal(data, dest) != nil {
		return errResponse
	}
	return nil
}
