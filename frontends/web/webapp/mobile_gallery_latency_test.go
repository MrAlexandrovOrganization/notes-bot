package webapp

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"notes-bot/frontends/web/config"
	"notes-bot/internal/diaryreview"
	"notes-bot/internal/galleryreview"
)

func galleryFixtureKey(i int) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprint(i)))) }

func galleryAlbumFixture(t testing.TB) []byte {
	t.Helper()
	list := galleryreview.AlbumList{Scope: "archive", Scanned: 600}
	for i := range 60 {
		list.Albums = append(list.Albums, galleryreview.Album{
			ID: uuid.NewString(), Revision: galleryFixtureKey(i), Title: "Альбом", Count: 10, Unconfirmed: 4,
			Cover: &galleryreview.Cover{PhotoID: galleryFixtureKey(i + 60), Box: []float64{0.1, 0.2, 0.3, 0.4}},
		})
	}
	catalog, err := json.Marshal(list)
	require.NoError(t, err)
	return catalog
}

// Measure complete mobile batches against a loopback Gallery with a fixed
// 12 ms service delay. No private fixtures, external API or credentials.
func BenchmarkGalleryAlbumsMobile(b *testing.B) {
	const prefix = "/mobile/v1/review/gallery/"
	var thumb bytes.Buffer
	require.NoError(b, jpeg.Encode(&thumb, image.NewGray(image.Rect(0, 0, 180, 180)), nil))
	catalog := galleryAlbumFixture(b)
	var list galleryreview.AlbumList
	require.NoError(b, json.Unmarshal(catalog, &list))
	key := galleryFixtureKey
	id := list.Albums[0].ID
	person := `{"id":"` + key(999) + `","name":"Лена"}`
	page := `{"album":{"id":"` + id + `","title":"Альбом","label":"","count":1,"unconfirmed":0},"faces":[],"people":[],"directory_available":false,"matches":{},"offset":0,"more":false,"photos":[]}`
	ready := strings.Replace(page, `"people":[],"directory_available":false`, `"people":[`+person+`],"directory_available":true`, 1)
	for _, tc := range []struct {
		name      string
		n, unique int
		path      string
	}{
		{"list", 1, 1, "albums"},
		{"parallel_list", 12, 1, "albums"},
		{"cold_directory", 1, 1, "albums/" + id + "?pending=true"},
		{"thumbnails", 12, 12, ""},
		{"repeated_thumbnails", 12, 3, ""},
	} {
		b.Run(tc.name, func(b *testing.B) {
			var calls, connections, wire atomic.Int64
			var published atomic.Bool
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				time.Sleep(12 * time.Millisecond)
				switch r.URL.Path {
				case "/api/notes/albums":
					_, _ = w.Write(catalog)
				case "/api/notes/albums/" + id:
					if published.Load() {
						_, _ = w.Write([]byte(ready))
					} else {
						_, _ = w.Write([]byte(page))
					}
				case "/api/notes/people/directory":
					published.Store(true)
					_, _ = w.Write([]byte(`{"stored":true}`))
				default:
					_, _ = w.Write(thumb.Bytes())
				}
			}))
			server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
				if state == http.StateNew {
					connections.Add(1)
				}
			}
			server.Start()
			defer server.Close()
			c, err := galleryreview.New(strings.TrimPrefix(server.URL, "http://"), "gallery.test", strings.Repeat("x", 48))
			require.NoError(b, err)
			a := &App{Gallery: c, Cfg: &config.Config{WebSessionSecret: "test-signing-secret"}, Logger: zap.NewNop(), Core: directoryCore{}, Review: directoryStore{directory: diaryreview.People{Names: []string{"Лена"}, IDs: map[string]string{"Лена": uuid.NewString()}}}}
			router := a.NewMobileRouter()
			token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
			samples := make([]time.Duration, b.N)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				published.Store(false)
				start := time.Now()
				var wg sync.WaitGroup
				for n := range tc.n {
					wg.Go(func() {
						path := tc.path
						if path == "" {
							path = "preview?size=small&id=" + key(n%tc.unique)
						}
						r := httptest.NewRequest("GET", prefix+path, nil)
						r.Header.Set("Authorization", "Bearer "+token)
						r.Header.Set("Accept-Encoding", "gzip")
						w := httptest.NewRecorder()
						router.ServeHTTP(w, r)
						if w.Code != 200 {
							b.Errorf("mobile status %d", w.Code)
						}
						wire.Add(int64(w.Body.Len()))
					})
				}
				wg.Wait()
				samples[i] = time.Since(start)
			}
			b.StopTimer()
			slices.Sort(samples)
			b.ReportMetric(float64(samples[(b.N-1)/2])/1e6, "p50_ms")
			b.ReportMetric(float64(samples[(b.N*95+99)/100-1])/1e6, "p95_ms")
			b.ReportMetric(float64(calls.Load())/float64(b.N), "upstream/batch")
			b.ReportMetric(float64(wire.Load())/float64(b.N), "bytes/batch")
			b.ReportMetric(float64(connections.Load()), "connections")
		})
	}
}

func TestGalleryAlbumsMobileGzip(t *testing.T) {
	catalog := galleryAlbumFixture(t)
	router, token := coverageRouter(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept-Encoding") != "gzip" {
			t.Error("Gallery client did not negotiate gzip")
		}
		w.Header().Set("Content-Encoding", "gzip")
		z := gzip.NewWriter(w)
		if r.URL.Query().Get("offset") == "60" {
			_, _ = z.Write([]byte(`{"albums":[],"scope":"archive"}`))
		} else {
			_, _ = z.Write(catalog)
		}
		_ = z.Close()
	})
	for _, tc := range []struct{ accept, suffix, encoding string }{
		{"", "", ""}, {"gzip;q=0", "", ""}, {"br, GZip", "", "gzip"}, {"gzip; q=0.5", "", "gzip"}, {"gzip", "?offset=60", ""},
	} {
		r := httptest.NewRequest("GET", "/mobile/v1/review/gallery/albums"+tc.suffix, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Accept-Encoding", tc.accept)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		require.Equal(t, http.StatusOK, w.Code)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		require.Contains(t, w.Header().Values("Vary"), "Accept-Encoding")
		require.Equal(t, tc.encoding, w.Header().Get("Content-Encoding"))
		if tc.suffix != "" {
			continue
		}
		data := w.Body.Bytes()
		if tc.encoding == "gzip" {
			require.Less(t, len(data), len(catalog))
			z, err := gzip.NewReader(w.Body)
			require.NoError(t, err)
			data, err = io.ReadAll(z)
			require.NoError(t, err)
			require.NoError(t, z.Close())
		}
		require.JSONEq(t, string(catalog), string(data))
	}
}

func TestGalleryMobileCancellationStatus(t *testing.T) {
	router, token := coverageRouter(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
	request := func(ctx context.Context) int {
		r := httptest.NewRequestWithContext(ctx, "GET", "/mobile/v1/review/gallery/preview?size=small&id="+galleryFixtureKey(1), nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w.Code
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.Equal(t, 499, request(ctx))
	expired, stop := context.WithTimeout(t.Context(), 0)
	defer stop()
	require.Equal(t, 503, request(expired))
	require.Equal(t, 503, request(t.Context()))
}
