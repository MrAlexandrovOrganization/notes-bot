package webapp

import (
	"context"
	"crypto/subtle"
	"io"
	"net/http"
	"strings"
	"time"

	"notes-bot/internal/diaryreview"
)

const (
	photoMapPath     = "/mobile/v1/photo-map"
	mapCookie        = "notes_photo_map"
	mapSessionPrefix = "photo-map-"
)

// IsPhotoMapRequest excludes private image identifiers and dates from traces.
func IsPhotoMapRequest(r *http.Request) bool {
	return r.URL.Path == photoMapPath || strings.HasPrefix(r.URL.Path, photoMapPath+"/")
}

func (a *App) photoMapEnabled() bool {
	return a.Gallery != nil && a.GeoReminders != nil && a.Cfg.RootID > 0 && a.Cfg.WebPassword != "" && a.Cfg.WebSessionSecret != ""
}

// This VPN-only instance owns Gallery access and the revocation table.
// A map cookie cannot be exchanged for a web, automation or native session.
func (a *App) registerPhotoMap(mux *http.ServeMux) {
	if !a.photoMapEnabled() {
		return
	}
	routes := http.NewServeMux()
	routes.HandleFunc("GET "+photoMapPath, a.photoMapView)
	routes.HandleFunc("POST "+photoMapPath+"/login", a.photoMapLogin)
	for _, path := range []string{"data", "thumb", "day", "view.js", "view.css"} {
		routes.HandleFunc("GET "+photoMapPath+"/"+path, a.photoMapView)
	}
	routes.HandleFunc("POST "+photoMapPath+"/logout", a.photoMapView)
	protect := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		if !cookieSecure(r) {
			w.WriteHeader(403)
			return
		}
		if sameOrigin(r) != nil || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			// A link opened from another site may only show the static login form.
			if r.Method == http.MethodGet && r.URL.Path == photoMapPath && r.Header.Get("Sec-Fetch-Mode") == "navigate" {
				writeMapText(w, "text/html", 200, mapLogin)
				return
			}
			w.WriteHeader(403)
			return
		}
		routes.ServeHTTP(w, r)
	})
	mux.Handle(photoMapPath, protect)
	mux.Handle(photoMapPath+"/", protect)
}

func (a *App) photoMapLogin(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if a.tooManyLoginAttempts(ip) {
		w.WriteHeader(429)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if r.ParseForm() != nil || subtle.ConstantTimeCompare([]byte(r.PostForm.Get("password")), []byte(a.Cfg.WebPassword)) != 1 {
		a.recordLoginFailure(ip)
		writeMapText(w, "text/html", 401, mapLoginError)
		return
	}
	expiry := time.Now().Add(30 * time.Minute)
	http.SetCookie(w, &http.Cookie{Name: mapCookie, Value: a.signSession(mapSessionPrefix+newSessionID(), expiry), Path: photoMapPath, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Expires: expiry})
	http.Redirect(w, r, photoMapPath, http.StatusSeeOther)
}

func writeMapText(w http.ResponseWriter, kind string, code int, s string) {
	w.Header().Set("Content-Type", kind+"; charset=utf-8")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, s)
}

func (a *App) photoMapView(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(mapCookie)
	var tok sessionToken
	var ok bool
	if err == nil {
		tok, ok = a.parseSession(cookie.Value)
	}
	path := strings.TrimPrefix(r.URL.Path, photoMapPath)
	if !ok || !strings.HasPrefix(tok.ID, mapSessionPrefix) || !a.activeSession(tok) {
		if path == "" {
			writeMapText(w, "text/html", 200, mapLogin)
		} else {
			w.WriteHeader(401)
		}
		return
	}
	switch path {
	case "/logout":
		a.revokeToken(tok)
		http.SetCookie(w, &http.Cookie{Name: mapCookie, Path: photoMapPath, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
		http.Redirect(w, r, photoMapPath, http.StatusSeeOther)
	case "":
		writeMapText(w, "text/html", 200, mapHTML)
	case "/view.js":
		writeMapText(w, "text/javascript", 200, mapJS)
	case "/view.css":
		writeMapText(w, "text/css", 200, mapCSS)
	case "/day":
		day := r.URL.Query().Get("date")
		if _, ok := parseReviewDate(day); !ok {
			w.WriteHeader(400)
			return
		}
		if a.Review == nil {
			w.WriteHeader(503)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		daily, err := a.Review.Daily(ctx, []string{day})
		if err != nil {
			w.WriteHeader(503)
			return
		}
		field, err := dayField(daily[day][diaryreview.KindPlaces])
		if err != nil {
			w.WriteHeader(503)
			return
		}
		mobileJSON(w, 200, field.Values)
	case "/thumb", "/data":
		snapshot := a.photoMap.current.Load()
		if snapshot == nil || !time.Now().Before(snapshot.until) {
			w.WriteHeader(503)
			return
		}
		if path == "/data" {
			w.Header().Set("X-Map-Version", snapshot.updated)
			if r.Method == http.MethodHead {
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(snapshot.data)
			return
		}
		id := r.URL.Query().Get("id")
		if !snapshot.ids[id] {
			w.WriteHeader(404)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		data, err := a.Gallery.Preview(ctx, id, "small")
		if err != nil {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(data)
	}
}
