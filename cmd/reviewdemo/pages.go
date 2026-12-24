package main

import (
	"embed"
	"io"
	"net/http"

	"notes-bot/frontends/web/views"
)

//go:embed web/*
var assets embed.FS

func login(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, `<!doctype html><html lang="ru"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Notes · Демо</title><body><main><h1>Notes · Демо</h1><p>Только вымышленные примеры. Используй ключ локального прототипа, не пароль Notes.</p><form method="post" action="/login"><label>Ключ демо <input name="token" type="password" required autocomplete="off"></label> <button>Войти</button></form></main></body></html>`)
}

func pages(m *http.ServeMux) {
	m.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/day", http.StatusFound) })
	m.Handle("GET /web/", http.FileServerFS(assets))
	for _, name := range []string{"notes.css", "notes-icon.png", "note-markdown.css", "english-tools.css", "web-voice.css"} {
		m.HandleFunc("GET /static/"+name, func(w http.ResponseWriter, r *http.Request) {
			http.ServeFile(w, r, "frontends/web/webapp/static/"+name)
		})
	}
	m.HandleFunc("GET /review", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = views.ReviewDemo().Render(views.WithReviewDemo(r.Context()), w)
	})
	m.HandleFunc("GET /day", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = views.Day(views.DayData{Today: true, DateTitle: "12 октября", Content: "После прогулки зашли за кофе у моста."}).Render(views.WithReviewDemo(r.Context()), w)
	})
}
