package main

import (
	"bytes"
	"encoding/json"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"testing"

	review "notes-bot/internal/reviewdemo"
)

func evidenceQueue(t *testing.T) (*review.Queue, http.Handler) {
	t.Helper()
	q, err := review.New("", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = review.Seed(q); err != nil {
		t.Fatal(err)
	}
	return q, handler(q, reviewer, provider)
}

func TestEvidenceForCurrentCard(t *testing.T) {
	q, h := evidenceQueue(t)
	validRef := regexp.MustCompile("^[a-z0-9-]+$")
	seen := map[string]bool{}
	images := map[string]bool{}
	days := map[string]bool{}
	raw := request(t, h, reviewer, "/api/mock", map[string]bool{"offline": true}, 200)
	for {
		before := q.Session()
		if !bytes.Equal(raw, request(t, h, reviewer, "/api/session", nil, 200)) {
			t.Fatal("action/mock and session representations differ")
		}
		var session displaySession
		if err := json.Unmarshal(raw, &session); err != nil {
			t.Fatal(err)
		}
		c := session.Card
		if c == nil {
			if before.Card != nil || len(seen) != 15 || len(days) != 10 || len(images) != 5 {
				t.Fatal("missing fixtures", len(seen), len(days), len(images))
			}
			break
		}
		if seen[c.ID] || len(c.Materials) == 0 || !reflect.DeepEqual(&c.Card, before.Card) {
			t.Fatal(c.ID)
		}
		seen[c.ID] = true
		if c.Provider == "gallery" && (len(c.Materials) != 2 || c.Materials[0].Kind != "image" || c.Materials[0].Ref != c.Subject || c.Materials[1].Kind != "note") {
			t.Fatal(c.Materials)
		}
		if c.Subject == "mentions-05-06" && (len(c.Materials) != 2 || c.Materials[0].Ref != "2024-10-12" || c.Materials[1].Ref != "2024-10-13") {
			t.Fatal("park comparison needs both days")
		}
		history := q.History()
		for _, m := range c.Materials {
			if m.Title == "" || m.Caption == "" || !validRef.MatchString(m.Ref) {
				t.Fatal(m)
			}
			path := "/api/evidence/" + m.Kind + "/" + m.Ref
			request(t, h, "", path, nil, 401)
			request(t, h, provider, path, nil, 401)
			request(t, h, reviewer, path+"%2fother", nil, 404)
			request(t, h, reviewer, "/api/evidence/other/"+m.Ref, nil, 404)
			req := httptest.NewRequest("GET", "http://"+addr+path, nil)
			req.Header.Set("Authorization", "Bearer "+reviewer)
			resp := httptest.NewRecorder()
			h.ServeHTTP(resp, req)
			if resp.Code != 200 || resp.Header().Get("Cache-Control") != "no-store" {
				t.Fatal(path, resp.Code)
			}
			switch m.Kind {
			case "note":
				days[m.Ref] = true
				var note struct{ Text string }
				if resp.Header().Get("Content-Type") != "application/json" || json.Unmarshal(resp.Body.Bytes(), &note) != nil || !strings.Contains(note.Text, m.Caption) || !strings.Contains(note.Text, "\n\n") || !strings.Contains(c.Context, m.Title) {
					t.Fatal("wrong note or excerpt", m)
				}
				encoded, _ := json.Marshal(note.Text)
				if bytes.Contains(raw, encoded) {
					t.Fatal("full text leaked into card")
				}
			case "image":
				images[m.Ref] = true
				if _, err := jpeg.DecodeConfig(resp.Body); err != nil || resp.Header().Get("Content-Type") != "image/jpeg" {
					t.Fatal("invalid image", m, err)
				}
			default:
				t.Fatal(m)
			}
		}
		if !reflect.DeepEqual(before, q.Session()) || !reflect.DeepEqual(history, q.History()) {
			t.Fatal("reading evidence changed the queue")
		}
		raw = request(t, h, reviewer, "/api/action", review.Action{ID: c.ID, Revision: c.Revision, Turn: c.Turn, Key: c.ID, Op: "unknown"}, 200)
		next := q.Session().Card
		for _, m := range c.Materials {
			if next != nil && m.Kind == "note" && strings.Contains(next.Context, m.Title) {
				continue
			}
			request(t, h, reviewer, "/api/evidence/"+m.Kind+"/"+m.Ref, nil, 404)
		}
	}
}

func TestPilotCannotAttachEvidence(t *testing.T) {
	_, h := evidenceQueue(t)
	c := review.Card{Provider: "pilot", Subject: "shot-03", ID: "pilot/shot-03", Key: "v1", Schema: 1, Kind: "photo.place", Question: "Где?", Revision: 1, Renderer: "text", Evidence: "demo:shot-03", Priority: 100}
	request(t, h, provider, "/api/provider/cards", displayCard{Card: c, Materials: []material{{Kind: "image", Ref: "shot-03"}}}, 400)
	request(t, h, provider, "/api/provider/cards", c, 204)
	raw := request(t, h, reviewer, "/api/session", nil, 200)
	if !bytes.Contains(raw, []byte(c.ID)) || bytes.Contains(raw, []byte("materials")) {
		t.Fatal("pilot selected evidence")
	}
	req := httptest.NewRequest("GET", "http://"+addr+"/web/photos/shot-03.jpg", nil)
	req.Header.Set("Authorization", "Bearer "+reviewer)
	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, req)
	if resp.Code != http.StatusNotFound {
		t.Fatal("photo exposed as a static asset")
	}
	for _, path := range []string{"/api/evidence/image/shot-03", "/api/evidence/note/2024-10-13", "/api/evidence/image/https:%2f%2fexample.org", "/photos/shot-03.jpg"} {
		request(t, h, reviewer, path, nil, 404)
	}
}
