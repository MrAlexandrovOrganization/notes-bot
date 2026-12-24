// Package reviewdemo implements a single-user, single-process review queue.
package reviewdemo

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	ErrConflict = errors.New("review state changed")
	ErrInvalid  = errors.New("invalid review request")
)

type Option struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type Card struct {
	ID         string   `json:"id"`
	Provider   string   `json:"provider"`
	Subject    string   `json:"subject"`
	Kind       string   `json:"kind"`
	Renderer   string   `json:"renderer"`
	Question   string   `json:"question"`
	Context    string   `json:"context"`
	Hypothesis string   `json:"hypothesis"`
	Evidence   string   `json:"evidence"`
	Key        string   `json:"key"`
	Revision   int      `json:"revision"`
	Priority   int      `json:"priority"`
	Schema     int      `json:"schema"`
	Options    []Option `json:"options"`
	Outcomes   []Option `json:"outcomes,omitempty"`
	Turn       int      `json:"turn"`
}

type Session struct {
	Card *Card `json:"card"`
	Done int   `json:"done"`

	Pending int    `json:"pending"`
	Skipped int    `json:"skipped"`
	Undo    string `json:"undo"`
	Offline bool   `json:"offline"`
}

type Action struct {
	ID       string `json:"id"`
	Key      string `json:"key"`
	Op       string `json:"op"`
	Value    string `json:"value"`
	Revision int    `json:"revision"`
	Turn     int    `json:"turn"`
}

type Event struct {
	ID         string     `json:"id"`
	Provider   string     `json:"provider"`
	Subject    string     `json:"subject"`
	Kind       string     `json:"kind"`
	Key        string     `json:"key"`
	Op         string     `json:"op"`
	Value      string     `json:"value"`
	State      string     `json:"state"`
	Revision   int        `json:"revision"`
	Version    int        `json:"version"`
	Attempts   int        `json:"attempts"`
	At         time.Time  `json:"at"`
	AcceptedAt *time.Time `json:"acceptedat,omitempty"`
}

type Queue struct {
	mu      sync.Mutex
	now     func() time.Time
	path    string
	data    snapshot
	offline bool
	draw    func() uint64
}

type item struct {
	Card    Card
	Created time.Time
	Rank    uint64
	Turn    int
	State   string
	Version int
}

type snapshot struct {
	Diary   *diaryIndex `json:"diary,omitempty"`
	Items   []item
	Events  []Event
	Actions map[string]Action
	Day     string
	Done    int
	Focus   string
	Undo    string
}

func blank(s string) bool { return strings.TrimSpace(s) == "" }

func (c Card) valid() bool {
	if c.Turn != 0 || c.Schema != 1 || c.Revision < 1 || blank(c.ID) || blank(c.Provider) || blank(c.Subject) || blank(c.Kind) || blank(c.Key) || blank(c.Question) {
		return false
	}
	switch c.Renderer {
	case "binary":
		if len(c.Options) != 2 {
			return false
		}
	case "choice":
		if len(c.Options) == 0 {
			return false
		}
	case "text":
		if len(c.Options) != 0 {
			return false
		}
	default:
		return false
	}
	seen := make(map[string]bool)
	for _, o := range c.Options {
		if blank(o.ID) || blank(o.Label) || seen[o.ID] || o.ID == "none" || o.ID == "not_applicable" || o.ID == "unknown" {
			return false
		}
		seen[o.ID] = true
	}
	for _, o := range c.Outcomes {
		if (o.ID != "none" && o.ID != "not_applicable") || blank(o.Label) || seen[o.ID] {
			return false
		}
		seen[o.ID] = true
	}
	return true
}

func (q *Queue) Submit(c Card) error {
	if !c.valid() {
		return ErrInvalid
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	var previous *item
	for i := range q.data.Items {
		it := &q.data.Items[i]
		old := it.Card
		if old.Provider == c.Provider && old.Key == c.Key {
			if sameCard(c, old) {
				return nil
			}
			return ErrConflict
		}
		same := old.Provider == c.Provider && old.Subject == c.Subject && old.Kind == c.Kind
		if same != (old.ID == c.ID) {
			return ErrConflict
		}
		if same && it.State != "stale" {
			previous = it
		}
	}
	if previous != nil && previous.Card.Revision >= c.Revision {
		return ErrConflict
	}
	c.Options = slices.Clone(c.Options)
	c.Outcomes = slices.Clone(c.Outcomes)
	return q.update(func(s *snapshot, now time.Time) {
		next := item{Card: c, Created: now, State: "open", Rank: q.draw()}
		if previous != nil {
			next.Version = previous.Version
			s.invalidate(previous.Card.ID)
		}
		s.Items = append(s.Items, next)
	})
}

func sameCard(a, b Card) bool {
	return a.ID == b.ID && a.Provider == b.Provider && a.Subject == b.Subject && a.Kind == b.Kind &&
		a.Renderer == b.Renderer && a.Question == b.Question && a.Context == b.Context && a.Hypothesis == b.Hypothesis &&
		a.Evidence == b.Evidence && a.Key == b.Key && a.Revision == b.Revision && a.Schema == b.Schema &&
		a.Priority == b.Priority && slices.Equal(a.Options, b.Options) && slices.Equal(a.Outcomes, b.Outcomes)
}

func (s *snapshot) invalidate(id string) {
	if s.Focus == id {
		s.Focus = ""
	}
	for i := range s.Items {
		if s.Items[i].Card.ID == id {
			s.Items[i].State = "stale"
		}
	}
	for i := range s.Events {
		e := &s.Events[i]
		if e.ID == id {
			if e.State == "pending" {
				e.State = "stale"
			}
			if e.Key == s.Undo {
				s.Undo = ""
			}
		}
	}
}

func (q *Queue) Cancel(provider, subject, kind string, revision int) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i := range q.data.Items {
		it := &q.data.Items[i]
		c := it.Card
		if c.Provider == provider && c.Subject == subject && c.Kind == kind && c.Revision == revision {
			if it.State == "stale" || it.State == "cancelled" {
				return nil
			}
			return q.update(func(s *snapshot, now time.Time) {
				s.invalidate(c.ID)
				s.Items[i].State = "cancelled"
			})
		}
	}
	return ErrConflict
}

func (s *snapshot) startDay(now time.Time) {
	day := now.Format(time.DateOnly)
	if s.Day == day {
		return
	}
	s.Day, s.Done, s.Undo = day, 0, ""
	for i := range s.Items {
		switch s.Items[i].State {
		case "later", "skip":
			s.Items[i].State = "open"
		}
	}
}

func (q *Queue) Session() Session {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.session(q.now())
}

func (q *Queue) session(now time.Time) Session {
	s := &q.data
	s.startDay(now)
	view := Session{Done: s.Done, Undo: s.Undo, Offline: q.offline}
	for _, e := range s.Events {
		if e.State == "pending" {
			view.Pending++
		}
	}
	// A persisted random rank shuffles ties once, identically on all devices.
	var selected *item
	for i := range s.Items {
		it := &s.Items[i]
		if it.State == "skip" {
			view.Skipped++
		}
		if it.State != "open" || (selected != nil && selected.Card.ID == s.Focus) {
			continue
		}
		if selected == nil || it.Card.ID == s.Focus || it.Card.Priority > selected.Card.Priority ||
			(it.Card.Priority == selected.Card.Priority && it.Rank < selected.Rank) {
			selected = it
		}
	}
	if selected != nil {
		c := selected.Card
		c.Turn = selected.Turn
		c.Options = slices.Clone(c.Options)
		c.Outcomes = slices.Clone(c.Outcomes)
		view.Card = &c
	}
	return view
}

func (q *Queue) Act(a Action) (Session, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	now := q.now()
	current := q.session(now)
	if blank(a.Key) {
		return current, ErrInvalid
	}
	if saved, ok := q.data.Actions[a.Key]; ok {
		if saved != a {
			return current, ErrConflict
		}
		return current, nil
	}
	if a.Op != "text" && a.Op != "answer" && a.Value != "" {
		return current, ErrInvalid
	}
	switch a.Op {
	case "continue":
		if current.Skipped == 0 || current.Card != nil {
			return current, ErrConflict
		}
	case "undo":
		if a.ID == "" || a.ID != current.Undo {
			return current, ErrConflict
		}
	default:
		c := current.Card
		if c == nil || a.ID != c.ID || a.Revision != c.Revision || a.Turn != c.Turn {
			return current, ErrConflict
		}
		switch a.Op {
		case "skip", "later", "unknown":
		case "none", "not_applicable":
			if !slices.ContainsFunc(c.Outcomes, func(o Option) bool { return o.ID == a.Op }) {
				return current, ErrInvalid
			}
		case "answer":
			if !slices.ContainsFunc(c.Options, func(o Option) bool { return o.ID == a.Value }) {
				return current, ErrInvalid
			}
		case "text":
			if c.Renderer == "binary" || blank(a.Value) || len(a.Value) > 2048 {
				return current, ErrInvalid
			}
		default:
			return current, ErrInvalid
		}
	}
	err := q.update(func(s *snapshot, _ time.Time) {
		s.Actions[a.Key] = a
		s.apply(a, now)
	})
	return q.session(now), err
}

func (s *snapshot) apply(a Action, now time.Time) {
	if a.Op == "continue" {
		for i := range s.Items {
			if s.Items[i].State == "skip" {
				s.Items[i].State = "open"
			}
		}
		return
	}
	undo := a.Op == "undo"
	id := a.ID
	if undo {
		id = s.Actions[a.ID].ID
	}
	for i := range s.Items {
		it := &s.Items[i]
		c := it.Card
		if c.ID != id || it.State == "stale" {
			continue
		}
		e := Event{ID: id, Provider: c.Provider, Subject: c.Subject, Kind: c.Kind, Revision: c.Revision, Key: a.Key, Op: a.Op, Value: a.Value, At: now, State: "local"}
		if undo {
			s.Focus = id
			s.Undo = ""
			prev := s.Actions[a.ID]
			if prev.Op != "skip" && prev.Op != "later" {
				s.Done--
				// A higher version retracts even an answer whose ACK was lost.
				for j := range s.Events {
					prior := &s.Events[j]
					if prior.Key == a.ID && prior.State == "pending" {
						prior.State = "stale"
					}
				}
				e.State = "pending"
			}
			it.State = "open"
		} else {
			s.Focus = ""
			it.Turn++
			s.Undo = a.Key
			switch a.Op {
			case "skip", "later":
				it.State = a.Op
			default:
				s.Done++
				it.State = "pending"
				e.State = "pending"
			}
		}
		if e.State == "pending" {
			it.Version++
			e.Version = it.Version
		}
		s.Events = append(s.Events, e)
		return
	}
}
