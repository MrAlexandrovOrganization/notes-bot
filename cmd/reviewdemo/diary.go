package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"notes-bot/frontends/web/views"
	review "notes-bot/internal/reviewdemo"
)

const diaryAddr = "127.0.0.1:18765"

type diaryPilot struct {
	mu    sync.Mutex
	queue *review.Diary
	read  loadDays
}

type diarySession struct {
	displaySession
	Mode string `json:"mode"`
}

func openPilot(ctx context.Context, dir string, read loadDays) (*diaryPilot, *os.File, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, nil, review.ErrInvalid
	}
	lock, err := os.Open(dir)
	if err != nil {
		return nil, nil, err
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, nil, err
	}
	d, err := review.OpenDiary(dir, nil)
	if errors.Is(err, os.ErrNotExist) {
		var sample []review.Fragment
		sample, err = selectSample(ctx, read, time.Now().In(time.FixedZone("MSK", 3*3600)))
		if err == nil {
			d, err = review.OpenDiary(dir, sample)
		}
	}
	if err != nil {
		lock.Close()
		return nil, nil, err
	}
	return &diaryPilot{queue: d, read: read}, lock, nil
}

// Fetch just the current day. No paragraph text or note body enters the journal.
func (p *diaryPilot) inspect(ctx context.Context, c *review.Card) (string, string, error) {
	f, ok := p.queue.Fragment(c.ID)
	if !ok {
		return "", "", review.ErrInvalid
	}
	days, err := p.read(ctx, f.Date)
	if err != nil {
		return "", "", errSource
	}
	body, ok := days[f.Date]
	if !ok {
		return "", "", errSource
	}
	if digest(body) != f.NoteHash || f.End > len(body) || digest(body[f.Start:f.End]) != f.Hash {
		if err = p.queue.Stale(c.ID); err != nil {
			return "", "", err
		}
		return "", "", review.ErrConflict
	}
	return body, body[f.Start:f.End], nil
}

func (p *diaryPilot) show(ctx context.Context) (diarySession, error) {
	for {
		s := p.queue.Session()
		out := diarySession{displaySession: displaySession{Session: s}, Mode: "diary"}
		if s.Card == nil {
			return out, nil
		}
		_, excerpt, err := p.inspect(ctx, s.Card)
		if errors.Is(err, review.ErrConflict) {
			continue
		}
		if err != nil {
			return diarySession{}, err
		}
		c := *s.Card
		date, _ := time.Parse(time.DateOnly, c.Context)
		c.Context = date.Format("02.01.2006")
		out.Card = &displayCard{Card: c, Materials: []material{{Kind: "note", Ref: c.Evidence, Title: c.Context, Caption: excerpt}}}
		return out, nil
	}
}

func (p *diaryPilot) act(ctx context.Context, a review.Action) (diarySession, error) {
	// Revalidate immediately before accepting a new decision. A replay for an
	// already answered card is resolved by the original action key in the queue.
	current := p.queue.Session().Card
	if current != nil && current.ID == a.ID && current.Turn == a.Turn && current.Revision == a.Revision {
		if _, _, err := p.inspect(ctx, current); err != nil {
			return diarySession{}, err
		}
	}
	if _, err := p.queue.Act(a); err != nil {
		return diarySession{}, err
	}
	return p.show(ctx)
}

func (p *diaryPilot) handler(token string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/session", func(w http.ResponseWriter, r *http.Request) {
		s, err := p.show(r.Context())
		result(w, s, err)
	})
	mux.HandleFunc("POST /api/action", func(w http.ResponseWriter, r *http.Request) {
		post(func(a review.Action) (any, error) { return p.act(r.Context(), a) })(w, r)
	})
	mux.HandleFunc("GET /api/evidence/note/{ref}", func(w http.ResponseWriter, r *http.Request) {
		c := p.queue.Session().Card
		if c == nil || c.Evidence != r.PathValue("ref") {
			w.WriteHeader(404)
			return
		}
		body, _, err := p.inspect(r.Context(), c)
		result(w, struct {
			Text string `json:"text"`
		}{body}, err)
	})
	public := http.NewServeMux()
	public.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = views.DiaryPilot().Render(r.Context(), w)
	})
	public.HandleFunc("GET /static/notes.css", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "frontends/web/webapp/static/notes.css")
	})
	for _, file := range []string{"review.js", "review.css"} {
		public.Handle("GET /web/"+file, http.FileServerFS(assets))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; form-action 'none'; base-uri 'none'; object-src 'none'")
		if r.Host != diaryAddr || r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+diaryAddr {
			w.WriteHeader(403)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			public.ServeHTTP(w, r)
			return
		}
		if !equal(r.Header.Get("Authorization"), "Bearer "+token) {
			w.WriteHeader(401)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		p.mu.Lock()
		defer p.mu.Unlock()
		if r.Context().Err() != nil {
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func runPilot(ctx context.Context) error {
	token := os.Getenv("REVIEW_DIARY_TOKEN")
	if len(token) < 32 || token == os.Getenv("REVIEW_DEMO_TOKEN") || token == os.Getenv("REVIEW_PILOT_TOKEN") {
		return review.ErrInvalid
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path := filepath.Join(home, ".local", "share", "notes-review-diary")
	p, lock, err := openPilot(ctx, path, serverDays)
	if err != nil {
		return err
	}
	defer lock.Close()
	srv := &http.Server{Addr: diaryAddr, Handler: p.handler(token), ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 30 * time.Second}
	go func() { <-ctx.Done(); _ = srv.Close() }()
	return srv.ListenAndServe()
}
