package reviewdemo

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Fragment points to the UTF-8 byte interval [Start, End) in one note.
// The caller validates both SHA-256 digests against the source before use.
type Fragment struct {
	Date     string `json:"date"`
	NoteHash string `json:"note_hash"`
	Hash     string `json:"hash"`
	Start    int    `json:"start"`
	End      int    `json:"end"`
}

type diaryIndex struct {
	Algorithm string              `json:"algorithm"`
	Fragments map[string]Fragment `json:"fragments"`
}

// Diary deliberately exposes no demo seeding, Tick or external delivery API.
type Diary struct {
	mu        sync.Mutex
	queue     *Queue
	fragments map[string]Fragment
}

const diaryAlgorithm = "manual-v1"

func diaryCard(subject, evidence string, f Fragment) Card {
	return Card{
		ID: "diary/" + subject, Subject: subject, Evidence: evidence, Key: subject + "/v1",
		Provider: "diary", Kind: "paragraph.hashtag", Schema: 1, Revision: 1, Renderer: "choice",
		Context: f.Date, Question: "Какой тег подходит этому абзацу?",
		Options:  []Option{{"thought", "#thought"}, {"idea", "#idea"}, {"reflection", "#reflection"}, {"coolstory", "#coolstory"}},
		Outcomes: []Option{{"none", "Без тега"}},
	}
}

func validFragment(f Fragment) bool {
	if _, err := time.Parse(time.DateOnly, f.Date); err != nil || f.Start < 0 || f.End <= f.Start {
		return false
	}
	for _, digest := range []string{f.Hash, f.NoteHash} {
		if len(digest) != 64 {
			return false
		}
		if _, err := hex.DecodeString(digest); err != nil {
			return false
		}
	}
	return true
}

func validUUID(s string) bool {
	return len(s) == 36 && uuid.Validate(s) == nil
}

// OpenDiary creates one fixed sample, or resumes it when fragments is nil.
// The journal is for one local owner process. It never contains note bodies.
func OpenDiary(dir string, fragments []Fragment) (*Diary, error) {
	if dir == "" {
		return nil, ErrInvalid
	}
	path := filepath.Join(dir, "diary.json")
	if fragments != nil {
		if err := createDiary(path, fragments); err != nil {
			return nil, err
		}
	}
	q, err := loadQueue(path, nil, true)
	if err != nil {
		return nil, err
	}
	idx := q.data.Diary
	if idx.Algorithm != diaryAlgorithm || len(idx.Fragments) != len(q.data.Items) || len(q.data.Items) == 0 || len(q.data.Items) > 10 {
		return nil, ErrInvalid
	}
	for _, it := range q.data.Items {
		c := it.Card
		f := idx.Fragments[c.ID]
		if !validFragment(f) || !validUUID(c.Subject) || !validUUID(c.Evidence) || !sameCard(c, diaryCard(c.Subject, c.Evidence, f)) {
			return nil, ErrInvalid
		}
	}
	d := &Diary{queue: q, fragments: idx.Fragments}
	if err = d.acknowledge(); err != nil {
		return nil, err
	}
	return d, nil
}

func createDiary(path string, fragments []Fragment) error {
	if len(fragments) < 1 || len(fragments) > 10 {
		return ErrInvalid
	}
	q, err := New("", nil)
	if err != nil {
		return err
	}
	idx := &diaryIndex{Algorithm: diaryAlgorithm, Fragments: map[string]Fragment{}}
	for _, f := range fragments {
		if !validFragment(f) {
			return ErrInvalid
		}
		for _, prev := range idx.Fragments {
			if prev.Date == f.Date && (prev.NoteHash != f.NoteHash || (prev.Start < f.End && f.Start < prev.End)) {
				return ErrConflict
			}
		}
		c := diaryCard(uuid.NewString(), uuid.NewString(), f)
		idx.Fragments[c.ID] = f
		if err = q.Submit(c); err != nil {
			return err
		}
	}
	q.data.Diary = idx
	// Publish the complete sample atomically without replacing an earlier one.
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return save(path, &q.data, true)
}

func (d *Diary) Session() Session { return d.queue.Session() }

// Preview projects the next card using the same persisted order as Session.
// Even a day rollover affects only the local copy. No action or receipt is made.
func (d *Diary) Preview(skipDays ...string) (Session, *Card) {
	q := d.queue
	q.mu.Lock()
	defer q.mu.Unlock()
	now := q.now()
	view := Queue{data: q.data}
	view.data.Items = slices.Clone(q.data.Items)
	current := view.session(now)
	if current.Card == nil {
		return current, nil
	}
	for i, it := range view.data.Items {
		if it.Card.ID == current.Card.ID || slices.Contains(skipDays, it.Card.Context) {
			view.data.Items[i].State = "skip"
		}
	}
	return current, view.session(now).Card
}

func (d *Diary) History() []Event { return d.queue.History() }
func (d *Diary) Fragment(id string) (Fragment, bool) {
	f, ok := d.fragments[id]
	return f, ok
}

// The pilot owner is the local Events journal. Queue.Act has already synced
// and published that entry before this ACK. A crash in between only replays
// the receipt. No model, network delivery or Markdown update is involved.
func (d *Diary) acknowledge() error {
	for _, e := range d.queue.Pending("diary") {
		if err := d.queue.Accept("diary", e.Key); err != nil {
			return err
		}
	}
	return nil
}

func (d *Diary) Act(a Action) (Session, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !validUUID(a.Key) || a.Op == "text" || (a.Op == "continue" && a.ID != "") {
		return d.Session(), ErrInvalid
	}
	a.Key = strings.ToLower(a.Key)
	if a.Op == "undo" {
		a.ID = strings.ToLower(a.ID)
	}
	if err := d.acknowledge(); err != nil {
		return d.Session(), err
	}
	if _, err := d.queue.Act(a); err != nil {
		return d.Session(), err
	}
	err := d.acknowledge()
	return d.Session(), err
}

func (d *Diary) Stale(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.Fragment(id); !ok {
		return ErrInvalid
	}
	if err := d.acknowledge(); err != nil {
		return err
	}
	return d.queue.Cancel("diary", strings.TrimPrefix(id, "diary/"), "paragraph.hashtag", 1)
}
