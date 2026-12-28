package webapp

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"time"
)

var (
	diagnosticUUID = regexp.MustCompile(`^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-4[a-fA-F0-9]{3}-[89ABab][a-fA-F0-9]{3}-[a-fA-F0-9]{12}$`)
	errDiagnostic  = errors.New("invalid diagnostic report")
)

type diagnosticReport struct {
	Version  int               `json:"version"`
	Incident string            `json:"incident_id"`
	Events   []diagnosticEvent `json:"events"`
}

type diagnosticEvent struct {
	At        int64   `json:"at"`
	Build     *int32  `json:"build"`
	Endpoint  string  `json:"endpoint"`
	State     string  `json:"state"`
	Operation *string `json:"operation_id,omitempty"`
	Request   *string `json:"request_id,omitempty"`
	Status    *int    `json:"status,omitempty"`
	Duration  *int    `json:"duration_ms,omitempty"`
	Retry     *uint8  `json:"retry,omitempty"`
}

// encoding/json alone accepts duplicate and case-insensitive keys, and null
// can silently turn into a zero value. Match every object member exactly once.
func diagnosticObject(data []byte, fields map[string]any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return errDiagnostic
	}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		if err != nil || !ok || fields[key] == nil {
			return errDiagnostic
		}
		var value json.RawMessage
		if d.Decode(&value) != nil || string(value) == "null" || json.Unmarshal(value, fields[key]) != nil {
			return errDiagnostic
		}
		delete(fields, key)
	}
	if token, err := d.Token(); err != nil || token != json.Delim('}') {
		return errDiagnostic
	}
	if _, err := d.Token(); err != io.EOF {
		return errDiagnostic
	}
	return nil
}

func (e *diagnosticEvent) UnmarshalJSON(data []byte) error {
	if diagnosticObject(data, map[string]any{
		"at": &e.At, "build": &e.Build, "endpoint": &e.Endpoint, "state": &e.State,
		"operation_id": &e.Operation, "request_id": &e.Request, "status": &e.Status,
		"duration_ms": &e.Duration, "retry": &e.Retry,
	}) != nil {
		return errDiagnostic
	}
	switch e.Endpoint {
	case "list", "detail", "queue", "suggestions", "preview", "assign", "quick", "decision", "suggestionDecision", "marks", "move":
	default:
		return errDiagnostic
	}
	switch e.State {
	case "started", "response", "offline", "timeout", "cancelled", "transport", "queued", "posting",
		"acked", "retry", "denied", "rejected", "dependency", "unknownMove", "cacheHit", "cacheMiss", "stale":
	default:
		return errDiagnostic
	}
	if e.Build == nil || *e.Build < 0 ||
		e.Operation != nil && !diagnosticUUID.MatchString(*e.Operation) ||
		e.Request != nil && !diagnosticUUID.MatchString(*e.Request) ||
		e.Status != nil && (*e.Status < 100 || *e.Status > 599) ||
		e.Duration != nil && (*e.Duration < 0 || *e.Duration > 3600000) {
		return errDiagnostic
	}
	return nil
}

func parseDiagnostic(data []byte) (diagnosticReport, error) {
	var r diagnosticReport
	if diagnosticObject(data, map[string]any{"version": &r.Version, "incident_id": &r.Incident, "events": &r.Events}) != nil ||
		r.Version != 1 || !diagnosticUUID.MatchString(r.Incident) || len(r.Events) < 1 || len(r.Events) > 160 {
		return diagnosticReport{}, errDiagnostic
	}
	return r, nil
}

func (r diagnosticReport) fresh(now time.Time) bool {
	for _, event := range r.Events {
		if event.At < now.Add(-7*24*time.Hour).Unix() || event.At > now.Add(5*time.Minute).Unix() {
			return false
		}
	}
	return true
}
