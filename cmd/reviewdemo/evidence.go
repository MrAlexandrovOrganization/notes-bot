package main

import (
	"embed"
	"net/http"
	"slices"

	review "notes-bot/internal/reviewdemo"
)

//go:embed photos/*.jpg
var demoPhotos embed.FS

type material struct {
	Kind    string `json:"kind"`
	Ref     string `json:"ref"`
	Title   string `json:"title"`
	Caption string `json:"caption"`
}

type displayCard struct {
	review.Card
	Materials []material `json:"materials,omitempty"`
}

type displaySession struct {
	review.Session
	Card *displayCard `json:"card"`
}

func withMaterials(s review.Session) displaySession {
	view := displaySession{Session: s}
	if c := s.Card; c != nil {
		view.Card = &displayCard{Card: *c, Materials: materialsFor(c)}
	}
	return view
}

// Only the built-in synthetic subjects have evidence. Never resolve a
// provider's Evidence value, URL or user-supplied path.
func materialsFor(c *review.Card) []material {
	if c == nil || c.Provider == "pilot" || c.ID != c.Provider+"/"+c.Subject || c.Revision != 1 {
		return nil
	}
	return demoMaterials[c.ID]
}

func evidenceHandler(q *review.Queue) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		kind, ref := r.PathValue("kind"), r.PathValue("ref")
		allowed := materialsFor(q.Session().Card)
		i := slices.IndexFunc(allowed, func(m material) bool { return m.Kind == kind && m.Ref == ref })
		if i < 0 {
			http.NotFound(w, r)
			return
		}
		m := allowed[i]
		switch m.Kind {
		case "note":
			if body, ok := demoDays[m.Ref]; ok {
				result(w, struct {
					Text string `json:"text"`
				}{body}, nil)
				return
			}
		case "image":
			if b, err := demoPhotos.ReadFile("photos/" + m.Ref + ".jpg"); err == nil {
				w.Header().Set("Content-Type", "image/jpeg")
				_, _ = w.Write(b)
				return
			}
		}
		http.NotFound(w, r)
	}
}
