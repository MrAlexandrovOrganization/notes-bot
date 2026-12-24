package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	review "notes-bot/internal/reviewdemo"
)

const reviewer = "demo-reviewer"
const provider = "demo-provider"

func request(t *testing.T, h http.Handler, token, path string, body any, code int) []byte {
	t.Helper()
	var b bytes.Buffer
	method := "GET"
	if body != nil {
		method = "POST"
		if err := json.NewEncoder(&b).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, "http://"+addr+path, &b)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, req)
	if resp.Code != code || resp.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%s %s got %d want %d", method, path, resp.Code, code)
	}
	return resp.Body.Bytes()
}

func TestScopedProducer(t *testing.T) {
	q, err := review.New("", nil)
	if err != nil {
		t.Fatal(err)
	}
	h := handler(q, reviewer, provider)
	const cards = "/api/provider/cards"
	const pending = "/api/provider/decisions"
	const ack = "/api/provider/ack"
	c := review.Card{Provider: "pilot", Subject: "day-1", ID: "pilot/1", Key: "v1", Schema: 1, Kind: "day.in_person", Question: "С кем ты виделся?", Revision: 1, Renderer: "text", Outcomes: []review.Option{{ID: "none", Label: "Ни с кем не виделся"}}}
	for _, path := range []string{"/api/session", "/api/history", "/review", "/web/visit.svg"} {
		request(t, h, "", path, nil, 401)
		request(t, h, provider, path, nil, 401)
	}
	request(t, h, reviewer, cards, c, 401)
	request(t, h, reviewer, pending, nil, 401)
	forged := c
	forged.Provider = "diary"
	request(t, h, provider, cards, forged, 400)
	for range 2 {
		request(t, h, provider, cards, c, 204)
	}
	a := review.Action{ID: c.ID, Revision: 1, Op: "not_applicable", Key: "k"}
	request(t, h, reviewer, "/api/action", a, 400)
	a.Op = "none"
	for range 2 {
		request(t, h, reviewer, "/api/action", a, 200)
	}
	for range 2 {
		var events []review.Event
		b := request(t, h, provider, pending, nil, 200)
		if json.Unmarshal(b, &events) != nil || len(events) != 1 || events[0].Op != "none" || events[0].Version != 1 || events[0].Key != "k" {
			t.Fatal("lost response replay")
		}
	}
	for range 2 {
		request(t, h, provider, ack, map[string]string{"key": "k"}, 204)
	}
	if string(request(t, h, provider, pending, nil, 200)) != "[]\n" {
		t.Fatal("delivery after ack")
	}
	request(t, h, reviewer, "/api/action", review.Action{ID: "k", Key: "u", Op: "undo"}, 200)
	c.Revision, c.Key = 2, "v2"
	request(t, h, provider, cards, c, 204)
	request(t, h, provider, ack, map[string]string{"key": "u"}, 409)
	a.Key = "late"
	request(t, h, reviewer, "/api/action", a, 409)
	request(t, h, provider, "/api/provider/cancel", map[string]any{"subject": c.Subject, "kind": c.Kind, "revision": 2}, 204)
	if q.Session().Card != nil {
		t.Fatal("cancelled question resurfaced")
	}
}

func TestLocalOnly(t *testing.T) {
	q, err := review.New("", nil)
	if err != nil {
		t.Fatal(err)
	}
	h := handler(q, reviewer, "")
	request(t, h, "", "/api/provider/decisions", nil, 401)
	for _, origin := range []string{"null", "https://example.org"} {
		req := httptest.NewRequest("GET", "http://"+addr+"/api/session", nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Authorization", "Bearer "+reviewer)
		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, req)
		if resp.Code != 403 {
			t.Fatal("origin accepted")
		}
	}
	request(t, h, reviewer, "/api/action", map[string]string{"key": strings.Repeat("x", 17000)}, 400)
	if !bytes.Contains(request(t, h, reviewer, "/day", nil, 200), []byte(`href="/review"`)) {
		t.Fatal("missing menu")
	}
}
