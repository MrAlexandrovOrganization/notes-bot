package huawei

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"go.uber.org/zap"
)

// A checkpoint covers a contiguous, successfully persisted range for one
// data type. A failed page replays the whole window with the same sample IDs.
type checkpoint struct {
	From  time.Time `json:"from"`
	Until time.Time `json:"until"`
}

const (
	day          = 24 * time.Hour
	progressFile = "progress.json"
)

func (c *client) enabled() []string {
	granted := strings.Fields(c.token.Scope)
	var names []string
	for _, scope := range c.cfg.Scopes {
		if len(granted) == 0 || slices.Contains(granted, scopePrefix+scope) {
			names = append(names, streams[scope]...)
		}
	}
	return names
}

func (c *client) collect(ctx context.Context, store Store, name string, start, end time.Time) error {
	switch name {
	case sleepType:
		return c.sleep(ctx, store, start, end)
	case activityType:
		return c.workouts(ctx, store, start, end)
	default:
		return c.details(ctx, store, name, start, end)
	}
}

// Pull fresh measurements first. Re-read two days on every poll for late
// uploads. Gaps after downtime and old history are filled in bounded windows.
func (c *client) window(now time.Time, p checkpoint, first bool) (time.Time, time.Time) {
	floor := now.Add(-time.Duration(c.cfg.Days) * day)
	if p.Until.IsZero() || p.Until.Before(floor) {
		return now.Add(-time.Duration(min(c.cfg.Days, 2)) * day), now
	}
	if p.Until.Before(now.Add(-2 * day)) {
		start := p.Until.Add(-day)
		if start.Before(floor) {
			start = floor
		}
		return start, p.Until.Add(2 * day)
	}
	if first || p.Until.Before(now) {
		return now.Add(-time.Duration(min(c.cfg.Days, 2)) * day), now
	}
	if p.From.After(floor) {
		start := p.From.Add(-3 * day)
		if start.Before(floor) {
			start = floor
		}
		// Overlap midnight boundaries, especially for sleep and workouts.
		return start, p.From.Add(12 * time.Hour)
	}
	return time.Time{}, time.Time{}
}

func (c *client) sync(ctx context.Context, store Store, progress map[string]checkpoint, now time.Time, pace time.Duration) error {
	names := c.enabled()
	if len(names) == 0 {
		return errAccess
	}
	var partial error
	// Round-robin avoids starving other metrics during a large backfill.
	for pass := range 16 {
		pending := make([]string, 0, len(names))
		for _, name := range names {
			p := progress[name]
			start, end := c.window(now, p, pass == 0)
			if start.IsZero() {
				continue
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(pace):
			}
			err := c.collect(ctx, store, name, start, end)
			if err != nil {
				if errors.Is(err, errAccess) || errors.Is(err, errResponse) {
					partial = err
					continue
				}
				return err
			}
			if p.From.IsZero() || p.From.After(start) || p.Until.Before(start) {
				p.From = start
			}
			if end.After(p.Until) {
				p.Until = end
			}
			progress[name] = p
			if err := c.write(progressFile, progress); err != nil {
				return err
			}
			pending = append(pending, name)
		}
		names = pending
		if len(names) == 0 {
			break
		}
	}
	return partial
}

// Run owns a single credential directory. Start exactly one worker per
// Huawei account. No URL, OAuth response, measurement or storage error is logged.
func Run(ctx context.Context, dir string, store Store, logger *zap.Logger) error {
	c, err := openClient(dir)
	if err != nil {
		return err
	}
	if c.read("token.json", &c.token) != nil || c.token.ClientID != c.cfg.ID || c.token.Refresh == "" || c.token.Access == "" {
		return errOAuth
	}
	progress := map[string]checkpoint{}
	if err := c.read(progressFile, &progress); (err != nil && !errors.Is(err, os.ErrNotExist)) || progress == nil {
		return errPrivate
	}
	for {
		err := c.sync(ctx, store, progress, time.Now().UTC().Truncate(time.Millisecond), time.Second)
		if ctx.Err() != nil {
			return nil
		}
		delay := 30 * time.Minute
		switch {
		case err == nil:
			logger.Info("Huawei sync cycle completed")
		case errors.Is(err, errPrivate):
			return err
		case errors.Is(err, errOAuth):
			logger.Warn("Huawei needs a new authorization. Replace the token and restart the worker.")
			<-ctx.Done()
			return nil
		case errors.Is(err, errNetwork), errors.Is(err, errSave):
			logger.Warn("Huawei sync interrupted. Retrying in five minutes.")
			delay = 5 * time.Minute
		case errors.Is(err, errRate):
			logger.Warn("Huawei rate limited. Retrying next cycle.")
		case errors.Is(err, errAccess):
			logger.Warn("Check granted Huawei scopes and Huawei Health sharing.")
		default:
			logger.Warn("Incomplete Huawei response. Retrying next cycle.")
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
	}
}
