package huawei

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"notes-bot/internal/health"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func reply(code int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

type memory struct {
	rows    map[string]health.Sample
	deleted map[string]bool
	fail    bool
}

func (m *memory) SaveHuawei(_ context.Context, samples []health.Sample) error {
	if m.fail {
		return errors.New("private row")
	}
	if m.rows == nil {
		m.rows = map[string]health.Sample{}
	}
	for _, s := range samples {
		m.rows[s.ID] = s
	}
	return nil
}
func (m *memory) DeleteHuawei(_ context.Context, ids []string) error {
	if m.deleted == nil {
		m.deleted = map[string]bool{}
	}
	for _, id := range ids {
		m.deleted[id] = true
		delete(m.rows, id)
	}
	return nil
}

func fixture(t *testing.T, scopes ...string) *client {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	conf := config{ID: "test", Secret: "example-secret", Redirect: "https://localhost/callback", Days: 1, Scopes: scopes}
	if err := (&client{dir: dir}).write("client.json", conf); err != nil {
		t.Fatal(err)
	}
	c, err := openClient(dir)
	if err != nil {
		t.Fatal(err)
	}
	c.token = credentials{ClientID: conf.ID, Access: "access", Refresh: "refresh", Expires: time.Now().Add(time.Hour)}
	return c
}

func TestCallbackBoundToStateAndRedirect(t *testing.T) {
	base := "https://localhost/callback"
	for _, raw := range []string{"https://example.net/callback?state=test&code=ok", base + "?code=ok", base + "?state=bad&code=ok", base + "?state=test&state=test&code=ok", base + "?state=test&code=ok&error=access_denied", base + "?state=test&code=ok#fragment", base + "?state=test&code=a&code=b"} {
		if _, err := callback(raw, base, "test"); !errors.Is(err, errOAuth) {
			t.Error("accepted invalid callback")
		}
	}
	if code, err := callback(base+"?code=code%2B1&state=test", base, "test"); err != nil || code != "code+1" {
		t.Fatal("valid authorization code rejected")
	}
}

func TestPrivateFilesAndReadOnlyScopes(t *testing.T) {
	c := fixture(t, "step.read")
	c.cfg.Scopes = []string{"step.write"}
	if err := c.write("client.json", c.cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := openClient(c.dir); !errors.Is(err, errPrivate) {
		t.Fatal("requested write permission")
	}
	c.cfg.Scopes = []string{"step.read"}
	if err := c.write("client.json", c.cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(c.dir, "client.json"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := openClient(c.dir); !errors.Is(err, errPrivate) {
		t.Fatal("read public client secret")
	}
}

func TestRefreshRotationAndNoRedirect(t *testing.T) {
	c := fixture(t, "step.read", "sleep.read")
	ctx := t.Context()
	issued := 0
	c.http.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		switch req.URL.String() {
		case tokenURL:
			if err := req.ParseForm(); err != nil || req.PostForm.Get("client_secret") != "example-secret" || req.Header.Get("Authorization") != "" {
				t.Fatal("invalid OAuth request")
			}
			issued++
			if issued == 1 {
				if req.PostForm.Get("refresh_token") != "refresh" {
					t.Fatal("incorrect refresh token")
				}
				return reply(200, `{"access_token":"second","refresh_token":"rotated","scope":"https://www.huawei.com/healthkit/step.read","expires_in":3600}`)
			}
			if req.PostForm.Get("refresh_token") != "rotated" {
				t.Fatal("stale refresh")
			}
			return reply(200, `{"access_token":"third","expires_in":3600}`)
		case apiURL + "probe":
			switch req.Header.Get("Authorization") {
			case "Bearer access":
				return reply(401, "private contents")
			case "Bearer second":
				return reply(200, "{}")
			case "Bearer third":
				res, _ := reply(307, "private contents")
				res.Header.Set("Location", "https://example.net/")
				return res, nil
			}
		}
		t.Fatal("unexpected external request")
		return nil, nil
	})
	if err := c.query(ctx, "probe", nil, &struct{}{}); err != nil {
		t.Fatal(err)
	}
	if len(c.enabled()) != 1 {
		t.Fatal("ungranted scope")
	}
	c.token.Expires = time.Time{}
	if err := c.query(ctx, "probe", nil, &struct{}{}); !errors.Is(err, errAccess) {
		t.Fatal("followed redirect or leaked provider response")
	}
	var saved credentials
	if c.read("token.json", &saved) != nil || saved.Refresh != "rotated" || saved.Access != "third" || issued != 2 {
		t.Fatal("refresh rotation not persisted")
	}
}

func TestActivityReplayAfterRateLimitAndDeletion(t *testing.T) {
	c := fixture(t, "activityrecord.read")
	now := time.UnixMilli(1700150400000).UTC()
	p := map[string]checkpoint{}
	store := &memory{}
	requests := 0
	c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.URL.Path != "/healthkit/v2/activityRecords" || r.Method != "GET" {
			t.Fatal("invalid activity URL")
		}
		if requests%2 == 1 {
			if len(r.URL.Query().Get("startTime")) != 13 {
				t.Fatal("expected milliseconds")
			}
			return reply(200, `{"activityRecord":[{"id":"sample","activityType":56,"startTime":1700100000000,"endTime":1700100600000,"activeTime":550000,"activitySummary":{"dataSummary":[{"dataTypeName":"com.huawei.continuous.distance.total","value":[{"fieldName":"distance","floatValue":1250}]},{"dataTypeName":"com.huawei.continuous.calories.burnt.total","value":[{"fieldName":"calories_total","floatValue":99}]}]}}],"hasMoreData":true,"cursor":"a+b"}`)
		}
		if r.URL.Query().Encode() != (url.Values{"cursor": {"a+b"}}).Encode() {
			t.Fatal("invalid cursor request")
		}
		if requests == 2 {
			return reply(429, "sensitive contents")
		}
		return reply(200, `{"deletedActivityRecord":[{"id":"deleted"}],"hasMoreData":false}`)
	})
	if err := c.sync(t.Context(), store, p, now, 0); !errors.Is(err, errRate) || len(p) != 0 {
		t.Fatal("saved incomplete checkpoint")
	}
	if err := c.sync(t.Context(), store, p, now, 0); err != nil {
		t.Fatal(err)
	}
	if len(p) != 1 || requests != 4 || len(store.rows) != 3 || len(store.deleted) != 3 || store.rows[digest("sample")+".workout"].Value != 550 {
		t.Fatal("incorrect replay, units or deletion")
	}
}

func TestSleepPhasesAndDetailsWithOverlaps(t *testing.T) {
	c := fixture(t, "sleep.read", "step.read")
	now := time.UnixMilli(1700150400000).UTC()
	p := map[string]checkpoint{}
	store := &memory{}
	c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/healthkit/v2/healthRecords":
			if len(r.URL.Query().Get("startTime")) != 19 || r.URL.Query().Get("subDataType") != phaseType {
				t.Fatal("invalid sleep query")
			}
			return reply(200, `{"healthRecords":[{"startTime":1700100000000000000,"endTime":1700100600000000000,"dataTypeName":"com.huawei.health.record.sleep","value":[{"fieldName":"all_sleep_time","integerValue":10},{"fieldName":"sleep_score","integerValue":82}],"subData":{"sleep":{"samplePoints":[{"startTime":1700100000000000000,"endTime":1700100600000000000,"dataTypeName":"com.huawei.continuous.sleep.fragment","value":[{"fieldName":"sleep_state","integerValue":3}]}]}}}]}`)
		case "/healthkit/v2/sampleSet:polymerize":
			var body struct {
				Start int64               `json:"startTime"`
				With  []map[string]string `json:"polymerizeWith"`
			}
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&body) != nil || body.Start != now.Add(-day).UnixMilli() || body.With[0]["dataTypeName"] != "com.huawei.continuous.steps.delta" {
				t.Fatal("invalid sampling query")
			}
			return reply(200, `{"group":[{"sampleSet":[{"samplePoints":[{"startTime":1700100000000000000,"endTime":1700100600000000000,"originalDataCollectorId":"sensitive-source","dataTypeName":"com.huawei.continuous.steps.delta","value":[{"fieldName":"steps_delta","integerValue":10}]}]}]}]}`)
		}
		return nil, errNetwork
	})
	for range 2 {
		if err := c.sync(t.Context(), store, p, now, 0); err != nil {
			t.Fatal(err)
		}
	}
	if len(store.rows) != 4 {
		t.Fatalf("expected 4 samples, got %d", len(store.rows))
	}
	for _, s := range store.rows {
		if strings.Contains(fmt.Sprint(s), "sensitive-source") {
			t.Fatal("leaked original collector")
		}
		if s.Metric == "sleep" && (s.Kind != "deep" || s.Value != 600 || s.End.Sub(s.Start) != 10*time.Minute) {
			t.Fatal("wrong sleep phase")
		}
		if s.Metric == "sleep_duration" && s.Value != 600 {
			t.Fatal("wrong sleep duration")
		}
	}
}

func TestNoCheckpointOnFailureOrNoConsent(t *testing.T) {
	c := fixture(t, "step.read")
	p := map[string]checkpoint{}
	store := &memory{fail: true}
	c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		res, _ := reply(200, `{"group":[{"sampleSet":[{"samplePoints":[{"startTime":1700100000000000000,"endTime":1700100600000000000,"dataTypeName":"com.huawei.continuous.steps.delta","value":[{"fieldName":"steps_delta","integerValue":10}]}]}]}]}`)
		if !store.fail {
			res.Header.Set("x-health-app-privacy", "2")
		}
		return res, nil
	})
	if err := c.sync(t.Context(), store, p, time.Now(), 0); err != errSave || len(p) != 0 {
		t.Fatal("unsafe storage error or checkpoint")
	}
	store.fail = false
	if err := c.sync(t.Context(), store, p, time.Now(), 0); err != errAccess || len(store.rows) != 0 || len(p) != 0 {
		t.Fatal("consent bypass")
	}
}

func TestAuthorizeInteractiveOffline(t *testing.T) {
	c := fixture(t, "step.read")
	c.token = credentials{}
	c.http.Transport = roundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != tokenURL || req.Method != http.MethodPost || req.ParseForm() != nil ||
			req.PostForm.Get("grant_type") != "authorization_code" || req.PostForm.Get("code") != "one+time" ||
			req.PostForm.Get("redirect_uri") != c.cfg.Redirect {
			t.Fatal("invalid token exchange")
		}
		return reply(200, `{"access_token":"sample","refresh_token":"renew","expires_in":3600}`)
	})
	in, write := io.Pipe()
	defer in.Close()
	defer write.Close()
	output, read := io.Pipe()
	defer read.Close()
	defer output.Close()
	done := make(chan error, 1)
	go func() { done <- c.authorize(t.Context(), in, read) }()
	data := make([]byte, 4096)
	count, err := output.Read(data)
	if err != nil {
		t.Fatal(err)
	}
	message := string(data[:count])
	if strings.Contains(message, c.cfg.Secret) {
		t.Fatal("client secret disclosed")
	}
	parts := strings.Split(message, "\n")
	u, err := url.Parse(parts[1])
	if err != nil || !strings.HasPrefix(u.String(), authURL+"?") || u.Query().Get("scope") != "openid "+scopePrefix+"step.read" || u.Query().Get("access_type") != "offline" || u.Query().Get("state") == "" {
		t.Fatal("invalid authorization URL")
	}
	_, err = fmt.Fprintf(write, "%s?state=%s&code=one%%2Btime\n", c.cfg.Redirect, u.Query().Get("state"))
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var saved credentials
	if c.read("token.json", &saved) != nil || saved.ClientID != c.cfg.ID || saved.Refresh != "renew" {
		t.Fatal("grant not persisted")
	}
}

func TestBackfillAndCatchUpWithIndependentStreams(t *testing.T) {
	c := fixture(t, "heartrate.read")
	c.cfg.Days = 10
	now := time.UnixMilli(1700150400000).UTC()
	p := map[string]checkpoint{}
	c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "heart_rate_variability") {
			return reply(403, "not authorized")
		}
		return reply(200, `{"group":[]}`)
	})
	for _, current := range []time.Time{now, now.Add(5 * day)} {
		if err := c.sync(t.Context(), &memory{}, p, current, 0); err != errAccess {
			t.Fatal("partial denial not reported")
		}
		if len(p) != 2 {
			t.Fatal("scope failure affected other measurements")
		}
		for _, state := range p {
			if !state.Until.Equal(current) || state.From.After(now.Add(-10*day)) {
				t.Fatal("incomplete backfill or catch-up")
			}
		}
	}
}
