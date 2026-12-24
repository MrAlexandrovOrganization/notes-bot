package reviewdemo

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
)

const diarySentinel = "Вымышленный текст для теста, который нельзя сохранять"

func sampleFragments(n int) []Fragment {
	fs := make([]Fragment, n)
	for i := range fs {
		text := fmt.Sprintf("%s %d", diarySentinel, i)
		fs[i] = Fragment{Date: fmt.Sprintf("2024-02-%02d", i+1), Start: 2, End: 2 + len(text), Hash: fmt.Sprintf("%x", sha256.Sum256([]byte(text))), NoteHash: fmt.Sprintf("%x", sha256.Sum256([]byte("# "+text)))}
	}
	return fs
}

func openDiaryTest(t *testing.T, dir string, fs []Fragment) *Diary {
	t.Helper()
	d, err := OpenDiary(dir, fs)
	mustOK(t, err)
	return d
}

func diaryAction(c *Card, op, value string) Action {
	return Action{Key: uuid.NewString(), ID: c.ID, Revision: c.Revision, Turn: c.Turn, Op: op, Value: value}
}

func TestDiaryResumeAndUndo(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	fs := sampleFragments(10)
	d := openDiaryTest(t, dir, fs)
	c := d.Session().Card
	if c.ID != "diary/"+c.Subject || !validUUID(c.Subject) || !validUUID(c.Evidence) || c.Evidence == c.Subject || c.Context == "" || c.Hypothesis != "" || c.Kind != "paragraph.hashtag" {
		t.Fatal(c)
	}
	if f, ok := d.Fragment(c.ID); !ok || f.Date != c.Context || !validFragment(f) {
		t.Fatal(f)
	}
	if _, err := OpenDiary(dir, fs); err != ErrConflict {
		t.Fatal(err)
	}
	if _, err := New(filepath.Join(dir, "diary.json"), nil); err != ErrConflict {
		t.Fatal("demo opened private journal")
	}
	a := diaryAction(c, "answer", "thought")
	s, err := d.Act(a)
	mustOK(t, err)
	if s.Done != 1 || s.Card.ID == c.ID || s.Pending != 0 || s.Undo != a.Key {
		t.Fatal(s)
	}
	d = openDiaryTest(t, dir, nil)
	a.Key = strings.ToUpper(a.Key)
	retry, err := d.Act(a)
	mustOK(t, err)
	if !reflect.DeepEqual(retry, s) || len(d.History()) != 1 {
		t.Fatal("duplicate response on resume")
	}
	undo := Action{ID: s.Undo, Key: uuid.NewString(), Op: "undo"}
	for range 2 {
		s, err = d.Act(undo)
		mustOK(t, err)
		d = openDiaryTest(t, dir, nil)
		if s.Done != 0 || s.Pending != 0 || s.Card.ID != c.ID || s.Card.Evidence != c.Evidence || s.Card.Turn != 1 {
			t.Fatal(s)
		}
	}
	events := d.History()
	if len(events) != 2 || events[0].Op != "answer" || events[1].Op != "undo" || events[1].Version != 2 {
		t.Fatal(events)
	}
	for _, e := range events {
		if e.State != "accepted" || e.AcceptedAt == nil || e.Attempts != 0 {
			t.Fatal(e)
		}
	}
	for i := range 10 {
		op := []string{"none", "unknown", "answer"}[i%3]
		value := ""
		if op == "answer" {
			value = "coolstory"
		}
		s, err = d.Act(diaryAction(s.Card, op, value))
		mustOK(t, err)
	}
	if s.Card != nil || s.Done != 10 || s.Pending != 0 {
		t.Fatal(s)
	}
	if e := d.History(); e[2].Op != "none" || e[3].Op != "unknown" {
		t.Fatal(e)
	}
}

func TestDiaryNoFreeText(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	d := openDiaryTest(t, dir, sampleFragments(1))
	c := d.Session().Card
	for _, a := range []Action{
		diaryAction(c, "text", diarySentinel), diaryAction(c, "answer", diarySentinel), diaryAction(c, "none", diarySentinel),
		diaryAction(c, "not_applicable", ""), {Op: "continue", ID: diarySentinel, Key: uuid.NewString()},
		{Op: "unknown", ID: c.ID, Revision: 1, Key: diarySentinel},
	} {
		if _, err := d.Act(a); err != ErrInvalid {
			t.Fatal("invalid input accepted", err)
		}
	}
	if len(d.History()) != 0 || d.Session().Card.ID != c.ID {
		t.Fatal("invalid action changed diary")
	}
	s, err := d.Act(diaryAction(c, "skip", ""))
	mustOK(t, err)
	if s.Skipped != 1 || s.Done != 0 {
		t.Fatal(s)
	}
	s, err = d.Act(Action{Key: uuid.NewString(), Op: "continue"})
	mustOK(t, err)
	s, err = d.Act(diaryAction(s.Card, "later", ""))
	mustOK(t, err)
	if s.Card != nil || s.Done != 0 || s.Pending != 0 {
		t.Fatal(s)
	}
	entries, err := os.ReadDir(dir)
	mustOK(t, err)
	if len(entries) != 1 || entries[0].Name() != "diary.json" {
		t.Fatal(entries)
	}
	path := filepath.Join(dir, "diary.json")
	data, err := os.ReadFile(path)
	mustOK(t, err)
	if bytes.Contains(data, []byte(diarySentinel)) || !bytes.Contains(data, []byte("manual-v1")) {
		t.Fatal("unexpected journal contents")
	}
	for _, p := range []string{dir, path} {
		info, err := os.Stat(p)
		mustOK(t, err)
		if info.Mode().Perm()&0077 != 0 {
			t.Fatal("public diary state")
		}
	}
}

func TestDiaryCrashBeforeAckAndStale(t *testing.T) {
	dir := t.TempDir()
	d := openDiaryTest(t, dir, sampleFragments(2))
	// Simulate exit after the recorded action but before local acknowledgement.
	a := diaryAction(d.Session().Card, "answer", "reflection")
	s, err := d.queue.Act(a)
	mustOK(t, err)
	if s.Pending != 1 {
		t.Fatal(s)
	}
	d = openDiaryTest(t, dir, nil)
	if e := d.History(); len(e) != 1 || e[0].AcceptedAt == nil || e[0].Attempts != 0 {
		t.Fatal(e)
	}
	c := d.Session().Card
	mustOK(t, d.Stale(c.ID))
	d = openDiaryTest(t, dir, nil)
	if _, err = d.Act(diaryAction(c, "answer", "idea")); err != ErrConflict {
		t.Fatal(err)
	}
	if d.Session().Card != nil || len(d.History()) != 1 {
		t.Fatal("stale answer accepted")
	}
}

func TestDiarySourceValidation(t *testing.T) {
	dir := t.TempDir()
	if _, err := OpenDiary(dir, nil); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	f := sampleFragments(1)[0]
	bad := f
	bad.Hash = diarySentinel
	for _, fs := range [][]Fragment{{}, sampleFragments(11), {bad}, {f, f}} {
		if _, err := OpenDiary(dir, fs); err == nil {
			t.Fatal("invalid source accepted")
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("saved invalid fragments")
	}
}

func TestDiaryFailedWriteNeverAcknowledged(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	d := openDiaryTest(t, dir, sampleFragments(1))
	before := d.Session()
	a := diaryAction(before.Card, "answer", "idea")
	mustOK(t, os.Rename(dir, dir+"-moved"))
	if _, err := d.Act(a); err == nil {
		t.Fatal("answer acknowledged without durable journal")
	}
	if !reflect.DeepEqual(before, d.Session()) || len(d.History()) != 0 {
		t.Fatal("failed write changed progress")
	}
	mustOK(t, os.Rename(dir+"-moved", dir))
	after, err := d.Act(a)
	mustOK(t, err)
	if after.Pending != 0 || after.Done != 1 || len(d.History()) != 1 {
		t.Fatal("failed retry after recovery")
	}
}

func TestDiaryPreviewDoesNotAdvance(t *testing.T) {
	dir := t.TempDir()
	d := openDiaryTest(t, dir, sampleFragments(3))
	first := d.Session()
	for _, op := range []string{"skip", "later", "none", "unknown", "answer"} {
		original := d.Session()
		history := d.History()
		now, next := d.Preview()
		if next == nil || next.ID == first.Card.ID || !reflect.DeepEqual(now, original) {
			t.Fatal(now, next)
		}
		next.Options[0].Label = "client copy"
		_, fresh := d.Preview()
		if fresh.Options[0].Label == "client copy" || fresh.ID != next.ID || !reflect.DeepEqual(d.Session(), original) || !reflect.DeepEqual(history, d.History()) {
			t.Fatal("preview mutated queue")
		}
		value := ""
		if op == "answer" {
			value = "idea"
		}
		s, err := d.Act(diaryAction(now.Card, op, value))
		mustOK(t, err)
		if !reflect.DeepEqual(s.Card, fresh) {
			t.Fatal("preview differs from confirmed card")
		}
		_, err = d.Act(Action{Key: uuid.NewString(), Op: "undo", ID: s.Undo})
		mustOK(t, err)
	}
}
