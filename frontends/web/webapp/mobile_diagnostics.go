package webapp

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	diagnosticPath  = "/mobile/v1/diagnostics"
	diagnosticLimit = 64 << 10
	diagnosticTTL   = 24 * time.Hour
)

type diagnosticReceipt struct {
	ID       string `json:"incident_id"`
	Received int64  `json:"received_at"`
}

type storedDiagnostic struct {
	receipt diagnosticReceipt
	expires time.Time
	report  json.RawMessage
}

// One App serves a single owner. Never share reports or limits between Apps.
// Only the re-encoded typed report is retained, never the incoming bytes.
type diagnosticStore struct {
	mu       sync.Mutex
	reports  map[string]storedDiagnostic
	attempts []time.Time
}

func (s *diagnosticStore) allow(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(s.attempts) > 0 && now.Sub(s.attempts[0]) >= time.Minute {
		s.attempts = s.attempts[1:]
	}
	if len(s.attempts) >= 6 {
		return false
	}
	s.attempts = append(s.attempts, now)
	return true
}

func (s *diagnosticStore) put(report diagnosticReport) (diagnosticReceipt, int) {
	data, err := json.Marshal(report)
	if err != nil || len(data) > diagnosticLimit {
		return diagnosticReceipt{}, http.StatusBadRequest
	}
	id := strings.ToLower(report.Incident)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if s.reports == nil {
		s.reports = make(map[string]storedDiagnostic)
	}
	if old, ok := s.reports[id]; ok && now.Before(old.expires) {
		if !bytes.Equal(old.report, data) {
			return diagnosticReceipt{}, http.StatusConflict
		}
		return old.receipt, http.StatusOK
	}
	// Do not invalidate an existing receipt when the oldest event ages
	// past the upload window between an accepted request and its retry.
	if !report.fresh(now) {
		return diagnosticReceipt{}, http.StatusBadRequest
	}
	if len(s.reports) >= 16 {
		return diagnosticReceipt{}, http.StatusTooManyRequests
	}
	receipt := diagnosticReceipt{ID: id, Received: now.Unix()}
	s.reports[id] = storedDiagnostic{receipt, now.Add(diagnosticTTL), data}
	time.AfterFunc(diagnosticTTL, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !time.Now().Before(s.reports[id].expires) {
			delete(s.reports, id)
		}
	})
	return receipt, http.StatusOK
}

func (s *diagnosticStore) get(w http.ResponseWriter, r *http.Request) {
	id := strings.ToLower(r.PathValue("incident"))
	s.mu.Lock()
	entry, ok := s.reports[id]
	s.mu.Unlock()
	if !ok || !time.Now().Before(entry.expires) || r.URL.RawQuery != "" {
		mobileError(w, http.StatusNotFound)
		return
	}
	mobileJSON(w, http.StatusOK, entry.report)
}

func (s *diagnosticStore) post(w http.ResponseWriter, r *http.Request) {
	if !s.allow(time.Now()) {
		mobileError(w, http.StatusTooManyRequests)
		return
	}
	if r.URL.RawQuery != "" || len(r.Header.Values("Content-Type")) != 1 || r.Header.Get("Content-Type") != "application/json" ||
		len(r.Header.Values("Content-Encoding")) != 1 || r.Header.Get("Content-Encoding") != "gzip" {
		mobileError(w, http.StatusUnsupportedMediaType)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, diagnosticLimit+1))
	if len(body) > diagnosticLimit {
		mobileError(w, http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil {
		mobileError(w, http.StatusBadRequest)
		return
	}
	source := bytes.NewReader(body)
	z, err := gzip.NewReader(source)
	if err != nil {
		mobileError(w, http.StatusBadRequest)
		return
	}
	defer z.Close()
	z.Multistream(false)
	data, err := io.ReadAll(io.LimitReader(z, diagnosticLimit+1))
	if len(data) > diagnosticLimit {
		mobileError(w, http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil || source.Len() != 0 {
		mobileError(w, http.StatusBadRequest)
		return
	}
	report, err := parseDiagnostic(data)
	if err != nil {
		mobileError(w, http.StatusBadRequest)
		return
	}
	receipt, status := s.put(report)
	if status != http.StatusOK {
		mobileError(w, status)
		return
	}
	mobileJSON(w, status, receipt)
}
