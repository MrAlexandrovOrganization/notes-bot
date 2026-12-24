package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	review "notes-bot/internal/reviewdemo"
)

const sampleText = "Проверочный абзац с уникальной меткой CHECK_MARKER для синтетической проверки."

func TestDiaryReadOnlySource(t *testing.T) {
	dir := t.TempDir()
	note := "---\r\ntags: daily\r\n---\r\n- [ ] Task\r\n---\r\n" + sampleText + "\r\n<!-- notes-bot:append:" + strings.Repeat("a", 64) + ":" + strings.Repeat("b", 64) + " -->\r\nВторой абзац про организацию встречи с друзьями в новом году.\r\n\r\n" + sampleText + " #idea уже есть"
	path := filepath.Join(dir, "12-Oct-2024.md")
	if err := os.WriteFile(path, []byte(note), 0600); err != nil {
		t.Fatal(err)
	}
	// Exercise the same Python program with a fixture-only root.
	root, _ := json.Marshal(dir)
	cmd := exec.Command("python3", "-I", "-B", "-", "2024-10-12", "2024-10-13")
	cmd.Stdin = strings.NewReader(strings.Replace(diaryReader, `"/home/maxim/Yandex.Disk/notes/Daily"`, string(root), 1))
	data, err := cmd.Output()
	var days map[string]string
	if err != nil || json.Unmarshal(data, &days) != nil {
		t.Fatal("reader failed")
	}
	body := days["2024-10-12"]
	if strings.Contains(body, "Task") || strings.Contains(body, "append") || strings.Contains(body, "daily") || days["2024-10-13"] != "" {
		t.Fatal("metadata leak")
	}
	got := candidates("2024-10-12", body)
	if len(got) != 1 || !strings.HasPrefix(body[got[0].Start:got[0].End], "Второй") {
		t.Fatal("expected second paragraph only (first ambiguous)")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != note {
		t.Fatal("source changed")
	}
}

func TestExcludeTaggedAndStructuredFragments(t *testing.T) {
	for _, s := range []string{"#idea " + sampleText, "- [ ] " + sampleText, sampleText + "\n#thought", "~~~\n\n" + sampleText + "\n\n~~~", "> " + sampleText, sampleText + " https://example.org", sampleText + "\n\n" + sampleText} {
		if len(candidates("2024-10-12", s)) != 0 {
			t.Fatal("ineligible fragment")
		}
	}
	d, err := selectSample(t.Context(), func(_ context.Context, dates ...string) (map[string]string, error) {
		if len(dates) != 7 || dates[0] != "2024-10-11" {
			t.Fatal(dates)
		}
		return map[string]string{dates[0]: sampleText}, nil
	}, time.Date(2024, 10, 12, 10, 0, 0, 0, time.UTC))
	if err != nil || len(d) != 1 || d[0].End != len(sampleText) {
		t.Fatal(err)
	}
}

func TestPrivatePilotHTTP(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	const date = "2024-10-11"
	body := sampleText + "\n\n#idea Уже размечено"
	offline := false
	source := func(ctx context.Context, dates ...string) (map[string]string, error) {
		if offline {
			return nil, errSource
		}
		return map[string]string{dates[0]: body}, nil
	}
	f := candidates(date, body)
	if _, err := review.OpenDiary(dir, f); err != nil {
		t.Fatal(err)
	}
	p, lock, err := openPilot(t.Context(), dir, source)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if _, other, e := openPilot(t.Context(), dir, source); e == nil {
		other.Close()
		t.Fatal("second process allowed")
	}
	h := p.handler("local-key")
	call := func(path string, a *review.Action, want int) []byte {
		t.Helper()
		var b bytes.Buffer
		method := "GET"
		if a != nil {
			method = "POST"
			_ = json.NewEncoder(&b).Encode(a)
		}
		req := httptest.NewRequest(method, "http://"+diaryAddr+path, &b)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer local-key")
		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, req)
		if resp.Code != want || resp.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("got %d want %d", resp.Code, want)
		}
		return resp.Body.Bytes()
	}
	bare := httptest.NewRecorder()
	h.ServeHTTP(bare, httptest.NewRequest("GET", "http://"+diaryAddr+"/api/session", nil))
	if bare.Code != 401 || bare.Body.Len() > 0 {
		t.Fatal("access without key")
	}
	if bytes.Contains(call("/", nil, 200), []byte("CHECK_MARKER")) {
		t.Fatal("public data")
	}
	call("/api/history", nil, 404)
	call("/api/provider/decisions", nil, 404)
	call("/api/mock", &review.Action{}, 404)
	var shown diarySession
	raw := call("/api/session", nil, 200)
	if json.Unmarshal(raw, &shown) != nil || shown.Mode != "diary" || shown.Card == nil || shown.Card.Materials[0].Caption != sampleText || bytes.Contains(raw, []byte("Уже размечено")) {
		t.Fatal("incorrect excerpt")
	}
	c := shown.Card
	path := "/api/evidence/note/" + c.Evidence
	if !bytes.Contains(call(path, nil, 200), []byte("Уже размечено")) {
		t.Fatal("missing full note")
	}
	call("/api/evidence/note/other", nil, 404)
	a := review.Action{ID: c.ID, Revision: c.Revision, Key: uuid.NewString(), Op: "answer", Value: "idea"}
	offline = true
	call("/api/action", &a, 503)
	if p.queue.Session().Done != 0 {
		t.Fatal("accepted without revalidation")
	}
	offline = false
	call("/api/action", &a, 200)
	call("/api/action", &a, 200)
	call(path, nil, 404)
	if p.queue.Session().Done != 1 {
		t.Fatal("duplicate response")
	}
	call("/api/action", &review.Action{ID: a.Key, Op: "undo", Key: uuid.NewString()}, 200)
	a.Turn = p.queue.Session().Card.Turn
	a.Key = uuid.NewString()
	body += " changed"
	call("/api/action", &a, 409)
	if p.queue.Session().Card != nil || p.queue.Session().Done != 0 {
		t.Fatal("stale response")
	}
	stored, err := os.ReadFile(filepath.Join(dir, "diary.json"))
	if err != nil || bytes.Contains(stored, []byte("CHECK_MARKER")) {
		t.Fatal("stored diary text")
	}
}

func TestDiaryPreviewAccessAndStaleness(t *testing.T) {
	const date = "2024-10-11"
	day := sampleText + "\n\nЕщё один синтетический абзац с обсуждением будущей поездки.\n\n#idea PRIVATE_TRAILER"
	d, err := review.OpenDiary(t.TempDir(), candidates(date, day))
	if err != nil {
		t.Fatal(err)
	}
	reads := 0
	p := &diaryPilot{queue: d, read: func(_ context.Context, dates ...string) (map[string]string, error) {
		reads++
		return map[string]string{dates[0]: day}, nil
	}}
	h := p.handler("synthetic")
	get := func(path string, auth bool, code int) []byte {
		t.Helper()
		r := httptest.NewRequest("GET", "http://"+diaryAddr+path, nil)
		if auth {
			r.Header.Set("Authorization", "Bearer synthetic")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != code || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(path, w.Code)
		}
		return w.Body.Bytes()
	}
	get("/api/preview", false, 401)
	raw := get("/api/session", true, 200)
	if reads != 1 || bytes.Contains(raw, []byte(`"preview"`)) {
		t.Fatal("first render waited for preview")
	}
	current, next := d.Preview()
	day += " changed"
	get("/api/preview", true, 409)
	day = strings.TrimSuffix(day, " changed")
	for range 2 {
		raw = get("/api/preview", true, 200)
		var view diarySession
		if json.Unmarshal(raw, &view) != nil || view.Card == nil || view.Card.ID != current.Card.ID || view.Preview == nil || view.Preview.ID != next.ID || len(view.Preview.Materials) != 1 || bytes.Contains(raw, []byte("PRIVATE_TRAILER")) {
			t.Fatal("unexpected preview")
		}
	}
	if len(d.History()) != 0 || d.Session().Done != 0 || d.Session().Card.ID != current.Card.ID {
		t.Fatal("preview advanced queue")
	}
	path := "/api/evidence/note/" + next.Evidence
	get(path, true, 404)
	c := current.Card
	confirmed, err := p.act(t.Context(), review.Action{ID: c.ID, Revision: c.Revision, Key: uuid.NewString(), Op: "answer", Value: "idea"})
	if err != nil || confirmed.Card.ID != next.ID || confirmed.Done != 1 {
		t.Fatal(err)
	}
	get(path, true, 200)
	raw = get("/api/preview", true, 200)
	if bytes.Contains(raw, []byte(`"preview"`)) {
		t.Fatal("last card got preview")
	}
}

func TestSlowPreviewNeverBlocksAnAnswer(t *testing.T) {
	const date = "2024-10-11"
	day := sampleText + "\n\nВторой абзац про организацию встречи с друзьями в новом году."
	d, err := review.OpenDiary(t.TempDir(), candidates(date, day))
	if err != nil {
		t.Fatal(err)
	}
	type previewKey struct{}
	started, release := make(chan struct{}), make(chan struct{})
	p := &diaryPilot{queue: d, read: func(ctx context.Context, dates ...string) (map[string]string, error) {
		if ctx.Value(previewKey{}) != nil {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return map[string]string{dates[0]: day}, nil
	}}
	h := p.handler("synthetic")
	request := func(ctx context.Context, method, path string, body []byte) int {
		r := httptest.NewRequestWithContext(ctx, method, "http://"+diaryAddr+path, bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer synthetic")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	result := make(chan int, 1)
	go func() { result <- request(context.WithValue(ctx, previewKey{}, true), "GET", "/api/preview", nil) }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("preview did not start")
	}
	c := d.Session().Card
	action, _ := json.Marshal(review.Action{ID: c.ID, Revision: c.Revision, Key: uuid.NewString(), Op: "skip"})
	status := request(ctx, "POST", "/api/action", action)
	close(release)
	if status != 200 || ctx.Err() != nil {
		t.Fatal("answer blocked by preview")
	}
	if <-result != 409 {
		t.Fatal("stale preview delivered")
	}
}

func TestPreviewSkipsEditedDayWithoutMutatingQueue(t *testing.T) {
	var fragments []review.Fragment
	for _, date := range []string{"2024-10-11", "2024-10-12", "2024-10-13"} {
		fragments = append(fragments, candidates(date, sampleText)...)
	}
	d, err := review.OpenDiary(t.TempDir(), fragments)
	if err != nil {
		t.Fatal(err)
	}
	current, stale := d.Preview()
	p := &diaryPilot{queue: d, read: func(_ context.Context, dates ...string) (map[string]string, error) {
		text := sampleText
		if dates[0] == stale.Context {
			text += " changed"
		}
		return map[string]string{dates[0]: text}, nil
	}}
	got, err := p.preview(t.Context())
	if err != nil || got.Preview == nil || got.Preview.ID == stale.ID || got.Preview.ID == current.Card.ID {
		t.Fatal("no eligible preview", err)
	}
	_, unchanged := d.Preview()
	if unchanged.ID != stale.ID || len(d.History()) != 0 {
		t.Fatal("preview mutated queue")
	}
	approved, err := p.act(t.Context(), review.Action{ID: current.Card.ID, Revision: current.Card.Revision, Key: uuid.NewString(), Op: "skip"})
	if err != nil || approved.Card.ID != got.Preview.ID {
		t.Fatal("preview differs from confirmed action", err)
	}
}
