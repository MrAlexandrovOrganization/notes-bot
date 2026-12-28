package webapp

import (
	"net/http"
	"strings"
	"time"

	"go.uber.org/zap"

	"notes-bot/internal/galleryreview"
)

const mobileAlbumsPath = "/mobile/v1/review/gallery/albums"

// PrivateDiagnosticRoute excludes even failed requests from URL-based
// access logs and OTel spans, including incident lookups and album details.
func PrivateDiagnosticRoute(r *http.Request) bool {
	return strings.HasPrefix(r.URL.Path, mobileFinancePath) || strings.HasPrefix(r.URL.Path, diagnosticPath) || strings.HasPrefix(r.URL.Path, mobileAlbumsPath) ||
		strings.HasPrefix(r.URL.Path, "/mobile/v1/review/gallery/people/photo-albums")
}

// Called only after mobile authentication. Endpoint names are static enums.
func (a *App) albumHandler(endpoint string, handler func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	next := a.galleryHandler(handler)
	return func(w http.ResponseWriter, r *http.Request) {
		log := a.Logger.With(zap.String("endpoint", endpoint))
		if values := r.Header.Values("X-Request-ID"); len(values) == 1 && diagnosticUUID.MatchString(values[0]) {
			id := strings.ToLower(values[0])
			log = log.With(zap.String("request_id", id))
			ctx := galleryreview.WithAlbumRequest(r.Context(), id, func(upstream string) {
				log.Info("gallery shared read", zap.String("upstream_request_id", upstream))
			})
			r = r.WithContext(ctx)
		}
		start := time.Now()
		writer := &responseWriter{ResponseWriter: w}
		next(writer, r)
		if writer.status == 0 {
			writer.status = http.StatusOK
		}
		log.Info("gallery response", zap.Int("status", writer.status), zap.Int64("duration_ms", time.Since(start).Milliseconds()))
	}
}
