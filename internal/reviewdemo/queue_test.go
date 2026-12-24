package reviewdemo

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func sample(id string) Card {
	return Card{Schema: 1, ID: id, Provider: "diary", Subject: id, Kind: "attendance", Key: "seed-" + id, Revision: 1, Question: "Был на встрече?", Renderer: "binary", Options: []Option{{"yes", "Да"}, {"no", "Нет"}}}
}
func mustOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func openQueue(t *testing.T, path string, now func() time.Time, cards ...Card) *Queue {
	t.Helper()
	q, err := New(path, now)
	mustOK(t, err)
	for _, c := range cards {
		mustOK(t, q.Submit(c))
	}
	return q
}
func act(t *testing.T, q *Queue, key, op, value string) Session {
	t.Helper()
	s := q.Session()
	a := Action{Key: key, Op: op, Value: value}
	switch op {
	case "undo":
		a.ID = s.Undo
	case "continue":
	default:
		if s.Card == nil {
			t.Fatal("missing card")
		}
		a.ID, a.Revision, a.Turn = s.Card.ID, s.Card.Revision, s.Card.Turn
	}
	s, err := q.Act(a)
	mustOK(t, err)
	return s
}

func TestDailyProgressAndPriority(t *testing.T) {
	now := time.Date(2026, 1, 7, 23, 59, 0, 0, time.FixedZone("local", 3*3600))
	q := openQueue(t, "", func() time.Time { return now })
	for i := range 12 {
		c := sample(fmt.Sprint(i))
		if i == 11 {
			c.Priority = 100
		}
		mustOK(t, q.Submit(c))
	}
	if s := q.Session(); s.Card.ID != "11" || s.Done != 0 {
		t.Fatal(s)
	}
	for i := range 11 {
		act(t, q, fmt.Sprint(i), "answer", "yes")
	}
	s := q.Session()
	if s.Card == nil || s.Done != 11 {
		t.Fatal(s)
	}
	now = now.Add(time.Minute)
	if next := q.Session(); next.Done != 0 || next.Card.ID != s.Card.ID || next.Undo != "" {
		t.Fatal(next)
	}
}

func TestSkipDeferAndUncertainty(t *testing.T) {
	now := time.Now()
	a, b, c := sample("a"), sample("b"), sample("c")
	a.Priority, b.Priority = 2, 1
	q := openQueue(t, "", func() time.Time { return now }, a, b, c)
	if s := act(t, q, "1", "skip", ""); s.Card.ID != "b" || s.Done != 0 || s.Skipped != 1 {
		t.Fatal(s)
	}
	if s := act(t, q, "2", "later", ""); s.Card.ID != "c" || s.Done != 0 || s.Pending != 0 {
		t.Fatal(s)
	}
	if s := act(t, q, "3", "unknown", ""); s.Card != nil || s.Done != 1 || s.Pending != 1 {
		t.Fatal(s)
	}
	if e := q.Pending("diary"); len(e) != 1 || e[0].Op != "unknown" || e[0].Value != "" {
		t.Fatal(e)
	}
	if s := act(t, q, "4", "continue", ""); s.Card.ID != "a" {
		t.Fatal(s)
	}
	if s := act(t, q, "5", "later", ""); s.Card != nil {
		t.Fatal(s)
	}
	if s := act(t, q, "6", "undo", ""); s.Card.ID != "a" || s.Pending != 1 || s.Done != 1 {
		t.Fatal(s)
	}
	act(t, q, "7", "answer", "yes")
	now = now.AddDate(0, 0, 1)
	if s := q.Session(); s.Card.ID != "b" || s.Done != 0 {
		t.Fatal(s)
	}
}

func TestManualAnswerSurvivesRecalculationAndDuplicateWrites(t *testing.T) {
	c := sample("a")
	q := openQueue(t, "", nil, c, c)
	a := Action{ID: c.ID, Revision: 1, Key: "a1", Op: "answer", Value: "no"}
	for range 2 {
		s, err := q.Act(a)
		mustOK(t, err)
		if s.Done != 1 || s.Pending != 1 || s.Card != nil {
			t.Fatal(s)
		}
	}
	a.Value = "yes"
	if _, err := q.Act(a); err != ErrConflict {
		t.Fatal(err)
	}
	a.Key = "different"
	if _, err := q.Act(a); err != ErrConflict {
		t.Fatal(err)
	}
	mustOK(t, q.Tick())
	mustOK(t, q.Submit(c))
	c.Key = "recalculate"
	c.Hypothesis = "yes"
	if err := q.Submit(c); err != ErrConflict {
		t.Fatal(err)
	}
	if e := q.History(); len(e) != 1 || e[0].Value != "no" || e[0].State != "accepted" || q.Session().Card != nil {
		t.Fatal(e)
	}
}

func TestSourceChangeAndCancellation(t *testing.T) {
	c := sample("a")
	q := openQueue(t, "", nil, c)
	act(t, q, "old", "answer", "no")
	c.Revision, c.Key = 2, "updated"
	mustOK(t, q.Submit(c))
	if _, err := q.Act(Action{ID: c.ID, Key: "late", Revision: 1, Op: "unknown"}); err != ErrConflict {
		t.Fatal(err)
	}
	if s := q.Session(); s.Pending != 0 || s.Undo != "" || s.Card.Revision != 2 {
		t.Fatal(s)
	}
	if err := q.Accept("diary", "old"); err != ErrConflict {
		t.Fatal(err)
	}
	act(t, q, "second", "unknown", "")
	mustOK(t, q.Cancel(c.Provider, c.Subject, c.Kind, 2))
	for _, r := range []int{1, 2} {
		c.Revision, c.Key = r, "recreate"
		if err := q.Submit(c); err != ErrConflict {
			t.Fatal(err)
		}
	}
	if s := q.Session(); s.Pending != 0 || s.Undo != "" || s.Card != nil {
		t.Fatal(s)
	}
	c.Revision, c.Key = 3, "rev3"
	mustOK(t, q.Submit(c))
	mustOK(t, q.Cancel(c.Provider, c.Subject, c.Kind, 2))
	act(t, q, "third", "answer", "yes")
	if e := q.History(); len(e) != 3 || e[0].State != "stale" || e[1].State != "stale" || e[2].Version != 3 {
		t.Fatal(e)
	}
}

func TestRetryAfterRestartAndUndoAccepted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	q := openQueue(t, path, nil, sample("a"))
	q.SetOffline(true)
	act(t, q, "1", "answer", "yes")
	for range 2 {
		mustOK(t, q.Tick())
	}
	q = openQueue(t, path, nil)
	if s := q.Session(); s.Card != nil || s.Pending != 1 || s.Done != 1 || s.Undo != "1" {
		t.Fatal(s)
	}
	for range 2 {
		mustOK(t, q.Tick())
	}
	if e := q.History(); len(e) != 1 || e[0].Attempts != 3 || e[0].State != "accepted" || e[0].AcceptedAt == nil {
		t.Fatal(e)
	}
	if s := act(t, q, "2", "undo", ""); s.Card.ID != "a" || s.Done != 0 || s.Pending != 1 {
		t.Fatal(s)
	}
	mustOK(t, q.Tick())
	if e := q.History(); len(e) != 2 || e[1].Op != "undo" || e[1].Version != 2 || e[1].State != "accepted" {
		t.Fatal(e)
	}
	if s := q.Session(); s.Card.ID != "a" || s.Pending != 0 {
		t.Fatal(s)
	}
}

func TestExternalOwnerLostReceiptAndUndoPending(t *testing.T) {
	c := sample("a")
	c.Provider = "pilot"
	q := openQueue(t, "", nil, c)
	act(t, q, "lost", "answer", "yes")
	mustOK(t, q.Tick())
	if e := q.Pending("pilot"); len(e) != 1 || e[0].Attempts != 0 {
		t.Fatal(e)
	}
	act(t, q, "retract", "undo", "")
	act(t, q, "replace", "answer", "no")
	if e := q.Pending("pilot"); len(e) != 1 || e[0].Op != "undo" || e[0].Version != 2 {
		t.Fatal(e)
	}
	if q.Accept("pilot", "lost") != ErrConflict || q.Accept("pilot", "replace") != ErrConflict || q.Accept("diary", "retract") != ErrConflict {
		t.Fatal("accepted invalid receipt")
	}
	for range 2 {
		mustOK(t, q.Accept("pilot", "retract"))
	}
	if e := q.Pending("pilot"); len(e) != 1 || e[0].Version != 3 || e[0].Value != "no" {
		t.Fatal(e)
	}
	for range 2 {
		mustOK(t, q.Accept("pilot", "replace"))
	}
	if s := q.Session(); s.Card != nil || s.Done != 1 || s.Pending != 0 {
		t.Fatal(s)
	}
}

func TestValidationAndAtomicWriteFailure(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	mustOK(t, os.Mkdir(dir, 0700))
	c := sample("a")
	q := openQueue(t, filepath.Join(dir, "state.json"), nil, c)
	c.ID = "other"
	c.Key = "different"
	if q.Submit(c) != ErrConflict {
		t.Fatal("duplicate subject")
	}
	c.Renderer = "script"
	if q.Submit(c) != ErrInvalid {
		t.Fatal("renderer")
	}
	if _, err := q.Act(Action{ID: "a", Revision: 1, Op: "answer", Value: "other", Key: "1"}); err != ErrInvalid {
		t.Fatal(err)
	}
	mustOK(t, os.Rename(dir, dir+"-moved"))

	if _, err := q.Act(Action{ID: "a", Revision: 1, Op: "unknown", Key: "2"}); err == nil {
		t.Fatal("expected write error")
	}
	if s := q.Session(); s.Done != 0 || s.Pending != 0 || s.Card.ID != "a" {
		t.Fatal(s)
	}
}

func TestSkipAllAndReturn(t *testing.T) {
	a := sample("a")
	a.Priority = 1
	q := openQueue(t, "", nil, a, sample("b"))
	act(t, q, "first", "skip", "")
	if s := act(t, q, "second", "skip", ""); s.Card != nil || s.Skipped != 2 || s.Done != 0 || s.Pending != 0 {
		t.Fatal(s)
	}
	if s := act(t, q, "resume", "continue", ""); s.Card.ID != "a" || s.Skipped != 0 {
		t.Fatal(s)
	}
}

func TestChoiceAndText(t *testing.T) {
	c, d := sample("a"), sample("b")
	c.Priority = 1
	c.Renderer = "choice"
	d.Renderer, d.Options = "text", nil
	q := openQueue(t, "", nil, c, d)
	act(t, q, "1", "text", "Другое")
	if _, err := q.Act(Action{ID: "b", Revision: 1, Op: "text", Value: " ", Key: "2"}); err != ErrInvalid {
		t.Fatal(err)
	}
	act(t, q, "2", "text", "Причал")
	if s := q.Session(); s.Card != nil || s.Pending != 2 || s.Done != 2 {
		t.Fatal(s)
	}
}

func TestRandomTieOrderPersistsAcrossClientsAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	q := openQueue(t, path, nil)
	ranks := []uint64{21, 7, 10}
	q.draw = func() uint64 { r := ranks[0]; ranks = ranks[1:]; return r }
	for _, id := range []string{"a", "b", "c"} {
		c := sample(id)
		c.Priority = 0
		mustOK(t, q.Submit(c))
	}
	for _, want := range []string{"b", "c", "a"} {
		if q.Session().Card.ID != want || q.Session().Card.ID != want {
			t.Fatal("unstable tie order")
		}
		q = openQueue(t, path, nil)
		if q.Session().Card.ID != want {
			t.Fatal("reshuffled after restart")
		}
		act(t, q, want, "unknown", "")
	}
}

func TestUndoProtectsAgainstStaleAnswer(t *testing.T) {
	c := sample("a")
	q := openQueue(t, "", nil, c)
	act(t, q, "first", "answer", "yes")
	high := sample("b")
	high.Priority = 100
	mustOK(t, q.Submit(high))
	s := act(t, q, "undo", "undo", "")
	if s.Card.ID != "a" || s.Card.Turn != 1 {
		t.Fatal(s)
	}
	if _, err := q.Act(Action{ID: "a", Revision: 1, Op: "answer", Value: "no", Key: "old-window"}); err != ErrConflict {
		t.Fatal(err)
	}
	if s := act(t, q, "new", "answer", "yes"); s.Card.ID != "b" || s.Done != 1 {
		t.Fatal(s)
	}
}

func TestScopedOutcomes(t *testing.T) {
	for _, op := range []string{"none", "not_applicable"} {
		c := sample("a")
		c.Outcomes = []Option{{op, "Не подходит"}}
		q := openQueue(t, "", nil, c)
		other := "none"
		if op == other {
			other = "not_applicable"
		}
		for _, a := range []Action{
			{ID: c.ID, Revision: 1, Op: other, Key: "1"},
			{ID: c.ID, Revision: 1, Op: op, Key: "2", Value: "yes"},
			{ID: c.ID, Revision: 1, Op: "answer", Value: op, Key: "3"},
		} {
			if _, err := q.Act(a); err != ErrInvalid {
				t.Fatal(a, err)
			}
		}
		if s := act(t, q, "4", op, ""); s.Done != 1 || s.Card != nil || s.Pending != 1 {
			t.Fatal(s)
		}
		mustOK(t, q.Tick())
		mustOK(t, q.Submit(c))
		if q.Session().Card != nil {
			t.Fatal("reappeared after acceptance")
		}
		e := q.History()
		if len(e) != 1 || e[0].Op != op || e[0].Value != "" || e[0].State != "accepted" {
			t.Fatal(e)
		}
	}
	q := openQueue(t, "", nil)
	c := sample("a")
	c.Turn = 1
	if q.Submit(c) != ErrInvalid {
		t.Fatal("producer turn accepted")
	}
	c.Turn = 0
	c.Options[0].ID = "none"
	if q.Submit(c) != ErrInvalid {
		t.Fatal("outcome in options")
	}
	c.Renderer, c.Options, c.Outcomes = "text", nil, []Option{{"run", "Недопустимо"}}
	if q.Submit(c) != ErrInvalid {
		t.Fatal("arbitrary outcome")
	}
}

func TestContinueOnlyWhenSkipped(t *testing.T) {
	q := openQueue(t, "", nil, sample("a"))
	act(t, q, "1", "later", "")
	if _, err := q.Act(Action{Key: "2", Op: "continue"}); err != ErrConflict {
		t.Fatal(err)
	}
}
