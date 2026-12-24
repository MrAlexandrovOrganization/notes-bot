package reviewdemo

import (
	"encoding/json"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// New opens a private demo snapshot. An empty path keeps state in memory.
func New(path string, now func() time.Time) (*Queue, error) {
	return loadQueue(path, now, false)
}

// A demo runner must never get access to a private diary journal or its ACKs.
func loadQueue(path string, now func() time.Time, diary bool) (*Queue, error) {
	if now == nil {
		now = time.Now
	}
	q := &Queue{path: path, now: now, draw: rand.Uint64}
	if path != "" {
		b, err := os.ReadFile(path)
		switch {
		case err == nil:
			if err = json.Unmarshal(b, &q.data); err != nil {
				return nil, err
			}
			if (q.data.Diary != nil) != diary {
				return nil, ErrConflict
			}
		case diary || !os.IsNotExist(err):
			return nil, err
		}
	}
	if q.data.Actions == nil {
		q.data.Actions = map[string]Action{}
	}
	q.data.startDay(now())
	return q, nil
}

// Call under q.mu. Cards/options and recorded timestamps are immutable.
// Failed writes must leave the visible state and the outbox unchanged.
func (q *Queue) update(fn func(*snapshot, time.Time)) error {
	next := q.data
	next.Items = slices.Clone(next.Items)
	next.Events = slices.Clone(next.Events)
	next.Actions = maps.Clone(next.Actions)
	fn(&next, q.now())
	if q.path != "" {
		if err := save(q.path, &next, false); err != nil {
			return err
		}
	}
	q.data = next
	return nil
}

func save(path string, data *snapshot, exclusive bool) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".review-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if exclusive {
		err := os.Link(f.Name(), path)
		if os.IsExist(err) {
			return ErrConflict
		}
		return err
	}
	return os.Rename(f.Name(), path)
}
