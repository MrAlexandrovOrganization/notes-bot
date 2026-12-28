package webapp

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"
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
	At       int64   `json:"at"`
	Endpoint string  `json:"endpoint"`
	State    string  `json:"state"`
	Request  *string `json:"request_id,omitempty"`
	diagnosticGeneral
	diagnosticDetail
}

type diagnosticGeneral struct {
	Build     *int32  `json:"build,omitempty"`
	Operation *string `json:"operation_id,omitempty"`
	Status    *int    `json:"status,omitempty"`
	Duration  *int    `json:"duration_ms,omitempty"`
	Retry     *uint8  `json:"retry,omitempty"`
}

// These optional observations belong exclusively to the details screen.
// Pointers distinguish an explicit false from an unavailable observation.
type diagnosticDetail struct {
	RouteNonce              *string `json:"route_nonce,omitempty"`
	HTTPStatus              *int    `json:"http_status,omitempty"`
	Elapsed                 *int    `json:"elapsed_ms,omitempty"`
	RetryIndex              *uint8  `json:"retry_index,omitempty"`
	Section                 *string `json:"section,omitempty"`
	ValidationFailure       *string `json:"validation_failure,omitempty"`
	BlockedReason           *string `json:"blocked_reason,omitempty"`
	OffsetZero              *bool   `json:"offset_zero,omitempty"`
	RevisionPresent         *bool   `json:"revision_present,omitempty"`
	TimelineRevisionPresent *bool   `json:"timeline_revision_present,omitempty"`
	Singleton               *bool   `json:"singleton,omitempty"`
	CacheHit                *bool   `json:"cache_hit,omitempty"`
	SameAlbum               *bool   `json:"same_album,omitempty"`
	SamePhoto               *bool   `json:"same_photo,omitempty"`
	SameFaceIfCached        *bool   `json:"same_face_if_cached,omitempty"`
	SamePerson              *bool   `json:"same_person,omitempty"`
	SameRevision            *bool   `json:"same_revision,omitempty"`
	CountChanged            *bool   `json:"count_changed,omitempty"`
	HasVerifiedPage         *bool   `json:"has_verified_page,omitempty"`
	AssignVisible           *bool   `json:"assign_visible,omitempty"`
	HideVisible             *bool   `json:"hide_visible,omitempty"`
	ActionsEnabled          *bool   `json:"actions_enabled,omitempty"`
}

func (d diagnosticDetail) valid(state string) bool {
	switch state {
	case "album_detail_request", "album_detail_result", "retry", "validation", "actions_state",
		"offline", "timeout", "cancelled", "transport":
	default:
		return false
	}
	if (state == "album_detail_result") != (d.HTTPStatus != nil) ||
		d.ValidationFailure != nil && state != "validation" ||
		d.BlockedReason != nil && state != "actions_state" {
		return false
	}
	return (d.RouteNonce == nil || diagnosticUUID.MatchString(*d.RouteNonce)) &&
		(d.HTTPStatus == nil || *d.HTTPStatus >= 100 && *d.HTTPStatus <= 599) &&
		(d.Elapsed == nil || *d.Elapsed >= 0 && *d.Elapsed <= 3600000) &&
		(d.Section == nil || slices.Contains([]string{"all", "pending", "plain"}, *d.Section)) &&
		(d.ValidationFailure == nil || slices.Contains([]string{
			"identity", "membership", "timeline", "singleton", "person", "page", "pagination", "revision",
		}, *d.ValidationFailure)) &&
		(d.BlockedReason == nil || slices.Contains([]string{
			"none", "loading", "conflict", "missing", "unverified", "revision",
			"selection", "pending", "decision", "unavailable", "saving", "failed",
		}, *d.BlockedReason))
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
	*e = diagnosticEvent{}
	if diagnosticObject(data, map[string]any{
		"at": &e.At, "build": &e.Build, "endpoint": &e.Endpoint, "state": &e.State,
		"operation_id": &e.Operation, "request_id": &e.Request, "status": &e.Status,
		"duration_ms": &e.Duration, "retry": &e.Retry,
		"route_nonce": &e.RouteNonce, "http_status": &e.HTTPStatus, "elapsed_ms": &e.Elapsed,
		"retry_index": &e.RetryIndex, "section": &e.Section, "validation_failure": &e.ValidationFailure,
		"blocked_reason": &e.BlockedReason, "offset_zero": &e.OffsetZero, "revision_present": &e.RevisionPresent,
		"timeline_revision_present": &e.TimelineRevisionPresent, "singleton": &e.Singleton, "cache_hit": &e.CacheHit,
		"same_album": &e.SameAlbum, "same_photo": &e.SamePhoto, "same_face_if_cached": &e.SameFaceIfCached,
		"same_person": &e.SamePerson, "same_revision": &e.SameRevision, "count_changed": &e.CountChanged,
		"has_verified_page": &e.HasVerifiedPage, "assign_visible": &e.AssignVisible, "hide_visible": &e.HideVisible,
		"actions_enabled": &e.ActionsEnabled,
	}) != nil || e.At <= 0 || e.Request != nil && !diagnosticUUID.MatchString(*e.Request) {
		return errDiagnostic
	}
	switch e.Endpoint {
	case "detail":
		if e.diagnosticGeneral != (diagnosticGeneral{}) || !e.diagnosticDetail.valid(e.State) {
			return errDiagnostic
		}
		return nil
	case "list", "queue", "suggestions", "preview", "assign", "quick", "decision", "suggestionDecision", "marks", "move":
	default:
		return errDiagnostic
	}
	switch e.State {
	case "started", "response", "offline", "timeout", "cancelled", "transport", "queued", "posting",
		"acked", "retry", "denied", "rejected", "dependency", "unknownMove":
	default:
		return errDiagnostic
	}
	if e.diagnosticDetail != (diagnosticDetail{}) || e.Build == nil || *e.Build < 0 ||
		e.Operation != nil && !diagnosticUUID.MatchString(*e.Operation) ||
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
