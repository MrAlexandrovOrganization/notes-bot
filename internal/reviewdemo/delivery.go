package reviewdemo

import (
	"slices"
	"time"
)

// Events double as a durable outbox. The owner deduplicates on provider + key
// and checks the subject revision and monotonically increasing answer version.
func (q *Queue) History() []Event {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := slices.Clone(q.data.Events)
	for i, e := range out {
		if e.AcceptedAt != nil {
			timestamp := *e.AcceptedAt
			out[i].AcceptedAt = &timestamp
		}
	}
	return out
}

// Pending exposes only the first unacknowledged version of each item.
func (q *Queue) Pending(provider string) []Event {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := []Event{}
	seen := map[string]bool{}
	for _, e := range q.data.Events {
		if e.Provider == provider && e.State == "pending" && !seen[e.ID] {
			out = append(out, e)
			seen[e.ID] = true
		}
	}
	return out
}

func (q *Queue) Accept(provider, key string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	waiting := map[string]bool{}
	for i, e := range q.data.Events {
		if e.Provider != provider {
			continue
		}
		if e.Key == key {
			if e.State == "accepted" {
				return nil
			}
			if e.State != "pending" || waiting[e.ID] {
				return ErrConflict
			}
			return q.update(func(s *snapshot, now time.Time) { s.accept(i, now) })
		}
		if e.State == "pending" {
			waiting[e.ID] = true
		}
	}
	return ErrConflict
}

func (s *snapshot) accept(index int, now time.Time) {
	e := &s.Events[index]
	e.State = "accepted"
	e.AcceptedAt = &now
	if e.Op == "undo" {
		return
	}
	for i := range s.Items {
		it := &s.Items[i]
		if it.Card.ID == e.ID && it.Card.Revision == e.Revision && it.Version == e.Version {
			it.State = "accepted"
			return
		}
	}
}

// SetOffline only controls the embedded synthetic owners.
func (q *Queue) SetOffline(offline bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.offline = offline
}

func mockEvent(e Event) bool {
	return e.State == "pending" && (e.Provider == "diary" || e.Provider == "gallery" || e.Provider == "location")
}

// Tick simulates one delivery pass. The local mock stores its receipt atomically
// with the queue ACK. External owners instead use Pending and Accept.
func (q *Queue) Tick() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !slices.ContainsFunc(q.data.Events, mockEvent) {
		return nil
	}
	return q.update(func(s *snapshot, now time.Time) {
		for i, e := range s.Events {
			if !mockEvent(e) {
				continue
			}
			s.Events[i].Attempts++
			if !q.offline {
				s.accept(i, now)
			}
		}
	})
}
