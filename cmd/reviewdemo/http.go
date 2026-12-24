package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	review "notes-bot/internal/reviewdemo"
)

func handler(q *review.Queue, token, pilot string) http.Handler {
	sessionID := rand.Text()
	user := http.NewServeMux()
	pages(user)
	user.HandleFunc("GET /api/session", func(w http.ResponseWriter, _ *http.Request) { result(w, withMaterials(q.Session()), nil) })
	user.HandleFunc("GET /api/evidence/{kind}/{ref}", evidenceHandler(q))
	user.HandleFunc("GET /api/history", func(w http.ResponseWriter, _ *http.Request) { result(w, q.History(), nil) })
	user.HandleFunc("POST /api/action", post(func(a review.Action) (any, error) {
		s, err := q.Act(a)
		return withMaterials(s), err
	}))
	user.HandleFunc("POST /api/mock", post(func(m struct{ Offline *bool }) (any, error) {
		if m.Offline == nil {
			return nil, review.ErrInvalid
		}
		q.SetOffline(*m.Offline)
		return withMaterials(q.Session()), nil
	}))
	owner := http.NewServeMux()
	owner.HandleFunc("POST /api/provider/cards", post(func(c review.Card) (any, error) {
		if c.Provider != "pilot" || !strings.HasPrefix(c.ID, "pilot/") || len(c.Options) > 12 {
			return nil, review.ErrInvalid
		}
		return nil, q.Submit(c)
	}))
	owner.HandleFunc("POST /api/provider/cancel", post(func(c struct {
		Subject, Kind string
		Revision      int
	}) (any, error) {
		return nil, q.Cancel("pilot", c.Subject, c.Kind, c.Revision)
	}))
	owner.HandleFunc("GET /api/provider/decisions", func(w http.ResponseWriter, _ *http.Request) { result(w, q.Pending("pilot"), nil) })
	owner.HandleFunc("POST /api/provider/ack", post(func(a struct{ Key string }) (any, error) { return nil, q.Accept("pilot", a.Key) }))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'; object-src 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Host != addr || r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+addr {
			w.WriteHeader(403)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16384)
		auth := r.Header.Get("Authorization")
		if strings.HasPrefix(r.URL.Path, "/api/provider/") {
			if pilot == "" || !equal(auth, "Bearer "+pilot) {
				w.WriteHeader(401)
				return
			}
			owner.ServeHTTP(w, r)
			return
		}
		if r.Method == "POST" && r.URL.Path == "/login" {
			if !equal(r.PostFormValue("token"), token) {
				w.WriteHeader(401)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "review_demo", Value: sessionID, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
			http.Redirect(w, r, "/day", http.StatusSeeOther)
			return
		}
		cookie, err := r.Cookie("review_demo")
		if !equal(auth, "Bearer "+token) && (auth != "" || err != nil || !equal(cookie.Value, sessionID)) {
			if r.Method == "GET" && r.URL.Path == "/" {
				login(w)
				return
			}
			w.WriteHeader(401)
			return
		}
		user.ServeHTTP(w, r)
	})
}

func equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func post[T any](apply func(T) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var v T
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if strings.Split(r.Header.Get("Content-Type"), ";")[0] != "application/json" || dec.Decode(&v) != nil || dec.Decode(new(any)) != io.EOF {
			result(w, nil, review.ErrInvalid)
			return
		}
		out, err := apply(v)
		result(w, out, err)
	}
}

func result(w http.ResponseWriter, v any, err error) {
	switch {
	case errors.Is(err, review.ErrInvalid):
		w.WriteHeader(400)
	case errors.Is(err, review.ErrConflict):
		w.WriteHeader(409)
	case errors.Is(err, errSource):
		w.WriteHeader(503)
	case err != nil:
		w.WriteHeader(500)
	case v == nil:
		w.WriteHeader(204)
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
}
