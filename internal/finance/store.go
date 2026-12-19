// Package finance keeps a bounded personal inbox outside the searchable diary.
// A single web process owns the volume and shares one Store across requests.
package finance

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

var (
	ErrInvalid   = errors.New("invalid finance event")
	ErrSensitive = errors.New("sensitive finance event")
	ErrNotFound  = errors.New("finance event not found")
	ErrFull      = errors.New("finance inbox full")
)

const (
	maxEvents  = 5000
	maxBytes   = 8 << 20
	maxKopecks = 99999999999
)

type Event struct {
	ID        string    `json:"id"`
	Source    string    `json:"source"`
	Body      string    `json:"body"`
	Kind      string    `json:"kind"`
	Kopecks   int64     `json:"kopecks"`
	At        time.Time `json:"at"`
	Confirmed bool      `json:"confirmed"`
}

type Store struct {
	dir string
	mu  sync.Mutex
	now func() time.Time
}

func New(dir string) *Store { return &Store{dir: dir, now: time.Now} }

func (s *Store) Token() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := os.ReadFile(filepath.Join(s.dir, "token"))
	if errors.Is(err, os.ErrNotExist) {
		return s.rotate()
	}
	if err != nil {
		return "", err
	}
	if _, err := hex.DecodeString(string(b)); len(b) != 64 || err != nil {
		return "", errors.New("invalid finance token file")
	}
	return string(b), nil
}

func (s *Store) Rotate() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rotate()
}

func (s *Store) rotate() (string, error) {
	var key [32]byte
	rand.Read(key[:])
	token := hex.EncodeToString(key[:])
	if err := s.write("token", []byte(token)); err != nil {
		return "", err
	}
	return token, nil
}

func (s *Store) Add(source, body string) error {
	source, body = strings.TrimSpace(source), strings.TrimSpace(body)
	if len(source) == 0 || len(source) > 128 || len(body) == 0 || len(body) > 2048 ||
		!utf8.ValidString(source) || !utf8.ValidString(body) || strings.ContainsAny(source, "\x00\r\n") || strings.ContainsRune(body, 0) {
		return ErrInvalid
	}
	if sensitive(source) || sensitive(body) {
		return ErrSensitive
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	events, err := s.read()
	if err != nil {
		return err
	}
	now := s.now().UTC()
	for _, e := range events {
		if e.Source == source && e.Body == body && now.Sub(e.At).Abs() <= 10*time.Second {
			return nil
		}
	}
	if len(events) >= maxEvents {
		return ErrFull
	}
	kind, amount := suggest(body)
	e := Event{ID: uuid.NewString(), Source: source, Body: body, Kind: kind, Kopecks: amount, At: now}
	return s.save(append(events, e))
}

func (s *Store) List() ([]Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	events, err := s.read()
	slices.Reverse(events)
	return events, err
}

func (s *Store) Label(id, kind string, kopecks int64) error {
	switch kind {
	case "unknown", "ignore":
		kopecks = 0
	case "expense", "income", "transfer", "refund":
		if kopecks < 1 || kopecks > maxKopecks {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	return s.edit(id, func(e *Event) {
		e.Kind, e.Kopecks, e.Confirmed = kind, kopecks, kind != "unknown"
	})
}

func (s *Store) Delete(id string) error { return s.edit(id, nil) }

func (s *Store) edit(id string, update func(*Event)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	events, err := s.read()
	if err != nil {
		return err
	}
	for i := range events {
		if events[i].ID != id {
			continue
		}
		if update == nil {
			events = slices.Delete(events, i, i+1)
		} else {
			update(&events[i])
		}
		return s.save(events)
	}
	return ErrNotFound
}

func (s *Store) read() ([]Event, error) {
	f, err := os.Open(filepath.Join(s.dir, "events.json"))
	if errors.Is(err, os.ErrNotExist) {
		return []Event{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBytes {
		return nil, ErrFull
	}
	var events []Event
	if json.Unmarshal(data, &events) != nil || events == nil {
		return nil, errors.New("invalid finance inbox file")
	}
	return events, nil
}

func (s *Store) save(events []Event) error {
	data, err := json.Marshal(events)
	if err != nil {
		return err
	}
	if len(data) > maxBytes {
		return ErrFull
	}
	return s.write("events.json", data)
}

func (s *Store) write(name string, data []byte) error {
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.dir, ".pending-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), filepath.Join(s.dir, name)); err != nil {
		return err
	}
	dir, err := os.Open(s.dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
