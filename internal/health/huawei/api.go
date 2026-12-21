package huawei

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"notes-bot/internal/health"
)

const apiURL = "https://health-api.cloud.huawei.com/healthkit/v2/"

var (
	errAccess = errors.New("huawei access not granted")
	errSave   = errors.New("huawei storage unavailable")
	errRate   = errors.New("huawei rate limited")
)

type Store interface {
	SaveHuawei(context.Context, []health.Sample) error
	DeleteHuawei(context.Context, []string) error
}

func (c *client) query(ctx context.Context, path string, body []byte, result any) error {
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 || time.Now().Add(time.Minute).After(c.token.Expires) {
			if err := c.refresh(ctx); err != nil {
				return err
			}
		}
		method := http.MethodGet
		if len(body) > 0 {
			method = http.MethodPost
		}
		req, err := http.NewRequestWithContext(ctx, method, apiURL+path, bytes.NewReader(body))
		if err != nil {
			return errResponse
		}
		req.Header.Set("Authorization", "Bearer "+c.token.Access)
		req.Header.Set("x-client-id", c.cfg.ID)
		req.Header.Set("Content-Type", "application/json; charset=UTF-8")
		res, err := c.http.Do(req)
		if err != nil {
			return errNetwork
		}
		if res.StatusCode == http.StatusUnauthorized {
			_ = res.Body.Close()
			continue
		}
		defer res.Body.Close()
		switch {
		case res.StatusCode == http.StatusTooManyRequests:
			return errRate
		case res.StatusCode >= 500:
			return errNetwork
		case res.StatusCode != http.StatusOK || res.Header.Get("x-health-app-privacy") == "2":
			return errAccess
		}
		return decode(res.Body, 8<<20, result)
	}
	return errOAuth
}

func save(ctx context.Context, store Store, rows []health.Sample) error {
	for len(rows) > 0 {
		n := min(len(rows), 1000)
		if err := store.SaveHuawei(ctx, rows[:n]); err != nil {
			return errSave
		}
		rows = rows[n:]
	}
	return nil
}

// Without a grouping interval Huawei returns individual points after its own
// source reconciliation. Requests use ms, the returned points use ns.
func (c *client) details(ctx context.Context, store Store, name string, start, end time.Time) error {
	request := struct {
		Start int64               `json:"startTime"`
		End   int64               `json:"endTime"`
		With  []map[string]string `json:"polymerizeWith"`
	}{start.UnixMilli(), end.UnixMilli(), []map[string]string{{"dataTypeName": name}}}
	body, err := json.Marshal(request)
	if err != nil {
		return errResponse
	}
	var result struct {
		Groups []struct {
			Sets []sampleSet `json:"sampleSet"`
		} `json:"group"`
	}
	if err := c.query(ctx, "sampleSet:polymerize", body, &result); err != nil {
		return err
	}
	if result.Groups == nil {
		return errResponse
	}
	for _, group := range result.Groups {
		for _, set := range group.Sets {
			if set.Cursor != "" {
				return errResponse
			}
			var rows []health.Sample
			for _, p := range set.Points {
				if p.Type != name {
					return errResponse
				}
				samples, err := p.samples(set.Collector)
				if err != nil || len(samples) == 0 {
					return errResponse
				}
				rows = append(rows, samples...)
			}
			if err := save(ctx, store, rows); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *client) sleep(ctx context.Context, store Store, start, end time.Time) error {
	q := url.Values{
		"startTime": {strconv.FormatInt(start.UnixNano(), 10)}, "endTime": {strconv.FormatInt(end.UnixNano(), 10)},
		"dataType": {sleepType}, "subDataType": {phaseType},
	}
	var result struct {
		Records []struct {
			point

			Sub map[string]sampleSet `json:"subData"`
		} `json:"healthRecords"`
		Cursor string `json:"cursor"`
	}
	if err := c.query(ctx, "healthRecords?"+q.Encode(), nil, &result); err != nil {
		return err
	}
	if result.Records == nil || result.Cursor != "" {
		return errResponse
	}
	for _, r := range result.Records {
		if r.Type != sleepType {
			return errResponse
		}
		rows, err := r.samples("sleep")
		if err != nil {
			return err
		}
		for _, set := range r.Sub {
			if set.Cursor != "" {
				return errResponse
			}
			for _, p := range set.Points {
				if p.Type != phaseType {
					continue
				}
				samples, err := p.samples(set.Collector)
				if err != nil {
					return err
				}
				rows = append(rows, samples...)
			}
		}
		if len(rows) == 0 {
			return errResponse
		}
		if err := save(ctx, store, rows); err != nil {
			return err
		}
	}
	return nil
}

func (c *client) workouts(ctx context.Context, store Store, start, end time.Time) error {
	q := url.Values{"startTime": {strconv.FormatInt(start.UnixMilli(), 10)}, "endTime": {strconv.FormatInt(end.UnixMilli(), 10)}}
	seen := make(map[string]bool)
	for range 100 {
		var result struct {
			Records []activity `json:"activityRecord"`
			Deleted []struct {
				ID string `json:"id"`
			} `json:"deletedActivityRecord"`
			More   bool   `json:"hasMoreData"`
			Cursor string `json:"cursor"`
		}
		if err := c.query(ctx, "activityRecords?"+q.Encode(), nil, &result); err != nil {
			return err
		}
		if result.Records == nil && result.Deleted == nil {
			return errResponse
		}
		var rows []health.Sample
		for _, r := range result.Records {
			samples, err := r.samples()
			if err != nil {
				return err
			}
			rows = append(rows, samples...)
		}
		if err := save(ctx, store, rows); err != nil {
			return err
		}
		var ids []string
		for _, r := range result.Deleted {
			if r.ID == "" {
				return errResponse
			}
			base := digest(r.ID)
			ids = append(ids, base+".workout", base+".workout_distance", base+".workout_energy")
		}
		if len(ids) > 0 && store.DeleteHuawei(ctx, ids) != nil {
			return errSave
		}
		if !result.More {
			return nil
		}
		if result.Cursor == "" || len(result.Cursor) > 4096 || seen[result.Cursor] {
			return errResponse
		}
		seen[result.Cursor] = true
		q = url.Values{"cursor": {result.Cursor}}
	}
	return errResponse
}
