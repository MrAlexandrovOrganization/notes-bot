package webapp

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"notes-bot/internal/galleryreview"
)

func gzipReport(t *testing.T, data string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	_, err := z.Write([]byte(data))
	require.NoError(t, err)
	require.NoError(t, z.Close())
	return b.Bytes()
}

func postReport(h http.Handler, token string, body []byte) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", diagnosticPath, bytes.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Content-Encoding", "gzip")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func reportJSON(id string, at int64) string {
	return fmt.Sprintf(`{"version":1,"incident_id":"%s","events":[{"at":%d,"build":424,"endpoint":"quick","state":"response","status":409,"retry":0,"duration_ms":50,"request_id":"da28b44e-7359-4784-9d67-db89c7ef74b4"}]}`, id, at)
}

func TestDiagnosticRoundTrip(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app, other := testApp(t), testApp(t)
		other.Cfg.WebSessionSecret = "independent-owner"
		logs, observed := observer.New(zap.InfoLevel)
		app.Logger = zap.New(logs)
		router := app.NewMobileRouter()
		now := time.Now()
		token := app.signSession(mobileSessionPrefix+newSessionID(), now.Add(48*time.Hour))
		otherToken := other.signSession(mobileSessionPrefix+newSessionID(), now.Add(time.Hour))
		id := strings.ToUpper(uuid.NewString())
		path := diagnosticPath + "/" + id
		raw := reportJSON(id, now.Add(-7*24*time.Hour).Unix())
		body := gzipReport(t, raw)
		for _, bad := range []string{"", otherToken, app.signSession(newSessionID(), now.Add(time.Hour))} {
			require.Equal(t, 401, postReport(router, bad, body).Code)
			require.Equal(t, 401, mobileRequest(router, "GET", path, bad, "").Code)
		}
		require.Equal(t, 303, postReport(app.NewRouter(), token, body).Code)
		result := postReport(router, token, body)
		require.Equal(t, 200, result.Code)
		require.JSONEq(t, fmt.Sprintf(`{"incident_id":"%s","received_at":%d}`, strings.ToLower(id), now.Unix()), result.Body.String())
		time.Sleep(time.Second)
		require.Equal(t, result.Body.String(), postReport(router, token, body).Body.String())
		require.Equal(t, 409, postReport(router, token, gzipReport(t, strings.Replace(raw, `"status":409`, `"status":503`, 1))).Code)
		get := mobileRequest(router, "GET", path, token, "")
		require.Equal(t, 200, get.Code)
		require.JSONEq(t, raw, get.Body.String())
		require.Equal(t, "no-store", get.Header().Get("Cache-Control"))
		require.Equal(t, 404, mobileRequest(other.NewMobileRouter(), "GET", path, otherToken, "").Code)
		require.Equal(t, 400, postReport(router, token, gzipReport(t, strings.Replace(raw, "quick", "https://secret.test", 1))).Code)
		require.Empty(t, observed.All(), "do not log diagnostic paths, incident IDs, or invalid bodies")
		require.True(t, PrivateDiagnosticRoute(httptest.NewRequest("GET", path, nil)))
		time.Sleep(diagnosticTTL)
		synctest.Wait()
		require.Empty(t, app.diagnostics.reports)
		require.Equal(t, 404, mobileRequest(router, "GET", path, token, "").Code)
	})
}

func TestDiagnosticSchema(t *testing.T) {
	now := time.Now()
	const id = "39d66054-92e4-4aeb-87a2-068b61683b3d"
	raw := reportJSON(id, now.Unix())
	for _, invalid := range [][2]string{
		{`"version":1`, `"version":1,"version":1`}, {`"version":1`, `"version":2`},
		{`"version":1`, `"Version":1`}, {`"version":1`, `"version":1,"url":"https://secrets.invalid"`},
		{`"retry":0`, `"retry":256`}, {`"retry":0`, `"retry":null`}, {`"retry":0`, `"retry":0,"\u0072etry":1`},
		{`"retry":0`, `"message":"Bearer synthetic"`}, {"quick", "quick\\n"},
		{"response", "/secret"}, {id, "https://private.test"}, {"da28b44e", "deadbeez"}, {"-4784-", "-5784-"},
		{`"build":424,`, ""}, {`"build":424`, `"build":-1`}, {`"build":424`, `"build":1.5`}, {`"build":424`, `"build":2147483648`},
		{`"status":409`, `"status":600`}, {`"status":409`, `"status":99`}, {`"duration_ms":50`, `"duration_ms":3600001`}, {"]}", "]}{}"},
	} {
		_, err := parseDiagnostic([]byte(strings.Replace(raw, invalid[0], invalid[1], 1)))
		require.Error(t, err, "%q", invalid)
	}
	for _, at := range []int64{now.Add(-7*24*time.Hour - time.Second).Unix(), now.Add(301 * time.Second).Unix()} {
		report, err := parseDiagnostic([]byte(reportJSON(id, at)))
		require.NoError(t, err)
		require.False(t, report.fresh(now))
	}
	var sample diagnosticReport
	require.NoError(t, json.Unmarshal([]byte(raw), &sample))
	event := sample.Events[0]
	for _, i := range []int{0, 1, 160, 161} {
		sample.Events = make([]diagnosticEvent, i)
		for index := range sample.Events {
			sample.Events[index] = event
		}
		data, err := json.Marshal(sample)
		require.NoError(t, err)
		_, err = parseDiagnostic(data)
		require.Equal(t, i == 0 || i > 160, err != nil)
	}
}

func TestDiagnosticBounds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := testApp(t)
		h := a.NewMobileRouter()
		token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
		body := gzipReport(t, reportJSON(uuid.NewString(), time.Now().Unix()))
		require.Equal(t, 415, mobileRequest(h, "POST", diagnosticPath, token, "{}").Code)
		require.Equal(t, 413, postReport(h, token, make([]byte, diagnosticLimit+1)).Code)
		require.Equal(t, 413, postReport(h, token, gzipReport(t, strings.Repeat("x", diagnosticLimit+1))).Code)
		require.Equal(t, 400, postReport(h, token, append(body, body...)).Code)
		require.Equal(t, 400, postReport(h, token, body[:len(body)-1]).Code)
		require.Equal(t, 400, postReport(h, token, []byte("Bearer synthetic")).Code)
		require.Equal(t, 429, postReport(h, token, body).Code)
		for i := 0; i < 16; i++ {
			if i%6 == 0 {
				time.Sleep(time.Minute)
			}
			require.Equal(t, 200, postReport(h, token, gzipReport(t, reportJSON(uuid.NewString(), time.Now().Unix()))).Code)
		}
		require.Equal(t, 429, postReport(h, token, body).Code)
	})
}

func TestAlbumCorrelation(t *testing.T) {
	a := testApp(t)
	core, logs := observer.New(zap.InfoLevel)
	a.Logger = zap.New(core)
	seen := make(chan string, 1)
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Header.Get("X-Request-ID")
		if r.URL.Path == "/api/notes/albums/quick-assign" {
			time.Sleep(10 * time.Millisecond)
			http.Error(w, "private details", 503)
			return
		}
		if r.URL.Path == "/api/notes/albums" {
			_, _ = w.Write([]byte(`{"albums":[],"scope":"archive"}`))
			return
		}
		http.Error(w, "private details", 409)
	}))
	defer service.Close()
	var err error
	a.Gallery, err = galleryreview.New(strings.TrimPrefix(service.URL, "http://"), "photos.test", strings.Repeat("x", 48))
	require.NoError(t, err)
	h := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	id := uuid.NewString()
	for _, headers := range [][]string{{strings.ToUpper(id)}, {"Bearer secret"}, {id, id}, {"da28b44e-7359-5784-9d67-db89c7ef74b4"}, nil} {
		want := ""
		if len(headers) == 1 && headers[0] == strings.ToUpper(id) {
			want = id
		}
		for _, path := range []string{mobileAlbumsPath, mobileAlbumsPath + "/" + uuid.NewString()} {
			r := httptest.NewRequest("GET", path, nil)
			for _, value := range headers {
				r.Header.Add("X-Request-ID", value)
			}
			h.ServeHTTP(httptest.NewRecorder(), r)
			require.Empty(t, seen)
			require.Empty(t, logs.All())
			r.Header.Set("Authorization", "Bearer "+token)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			code, endpoint := 200, "list"
			if path != mobileAlbumsPath {
				code, endpoint = 409, "detail"
			}
			require.Equal(t, code, w.Code)
			require.Len(t, seen, 1)
			require.Equal(t, want, <-seen)
			entries := logs.TakeAll()
			require.Len(t, entries, 1)
			fields := entries[0].ContextMap()
			require.Equal(t, endpoint, fields["endpoint"])
			require.EqualValues(t, code, fields["status"])
			require.Contains(t, fields, "duration_ms")
			if want != "" {
				require.Equal(t, want, fields["request_id"])
				delete(fields, "request_id")
			}
			require.Len(t, fields, 3)
		}
	}

	input := fmt.Sprintf(`{"request_id":"%s","albums":[{"id":"%s","revision":"%s"}],"person_id":"%s"}`, uuid.NewString(), uuid.NewString(), strings.Repeat("a", 64), strings.Repeat("b", 64))
	r := httptest.NewRequest("POST", mobileAlbumsPath+"/quick-assign", strings.NewReader(input))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("X-Request-ID", id)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	require.Equal(t, 503, w.Code)
	require.Len(t, seen, 1)
	require.Equal(t, id, <-seen)
	entries := logs.TakeAll()
	require.Len(t, entries, 1)
	fields := entries[0].ContextMap()
	require.Equal(t, id, fields["request_id"])
	require.Equal(t, "quick", fields["endpoint"])
	require.EqualValues(t, 503, fields["status"])
	require.GreaterOrEqual(t, fields["duration_ms"], int64(10))
	require.Len(t, fields, 4)
}

func TestDiagnosticAlbumDetail(t *testing.T) {
	a := testApp(t)
	core, logs := observer.New(zap.InfoLevel)
	a.Logger = zap.New(core)
	h := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	id, route, request := uuid.NewString(), uuid.NewString(), uuid.NewString()
	common := fmt.Sprintf(`"at":%d,"endpoint":"detail","route_nonce":"%s","request_id":"%s"`, time.Now().Unix(), route, request)
	raw := fmt.Sprintf(`{"version":1,"incident_id":"%s","events":[
		{%s,"state":"album_detail_request","section":"pending","offset_zero":true,"revision_present":true,"timeline_revision_present":false},
		{%s,"state":"album_detail_result","http_status":409,"elapsed_ms":125,"retry_index":0},
		{%s,"state":"validation","validation_failure":"membership","singleton":true,"cache_hit":true,"same_album":true,"same_photo":false,"same_face_if_cached":false,"same_person":true,"same_revision":false,"count_changed":true},
		{%s,"state":"actions_state","blocked_reason":"unverified","has_verified_page":false,"assign_visible":false,"hide_visible":true,"actions_enabled":false}
	]}`, id, common, common, common, common)
	result := postReport(h, token, gzipReport(t, raw))
	require.Equal(t, 200, result.Code)
	get := mobileRequest(h, "GET", diagnosticPath+"/"+id, token, "")
	require.JSONEq(t, raw, get.Body.String())
	for _, invalid := range [][2]string{
		{`"state":"validation"`, `"state":"validation","http_status":409`},
		{`"state":"album_detail_result"`, `"state":"response"`},
		{`"cache_hit":true`, `"cache_hit":true,"build":1`},
		{route, "https://secret.test"},
	} {
		require.Equal(t, 400, postReport(h, token, gzipReport(t, strings.Replace(raw, invalid[0], invalid[1], 1))).Code)
	}
	require.Empty(t, logs.All())
}

func TestDiagnosticDetailSeparation(t *testing.T) {
	for _, field := range []string{
		`"operation_id":"da28b44e-7359-4784-9d67-db89c7ef74b4"`, `"build":0`, `"retry":0`, `"status":409`, `"duration_ms":0`,
		`"section":"other"`, `"section":""`, `"revision":1`, `"validation_failure":"private"`, `"blocked_reason":"https://secret.test"`,
		`"retry_index":256`, `"elapsed_ms":-1`, `"elapsed_ms":3600001`, `"http_status":600`, `"http_status":99`,
		`"cache_hit":0`, `"assign_visible":"true"`, `"same_photo":null`, `"route_nonce":"da28b44e-7359-5784-9d67-db89c7ef74b4"`,
	} {
		var event diagnosticEvent
		if !strings.HasPrefix(field, `"http_status"`) {
			field = `"http_status":200,` + field
		}
		require.Error(t, json.Unmarshal([]byte(`{"at":1,"endpoint":"detail","state":"album_detail_result",`+field+`}`), &event), field)
	}
	for _, field := range []string{`"route_nonce":"da28b44e-7359-4784-9d67-db89c7ef74b4"`, `"http_status":409`, `"elapsed_ms":0`, `"retry_index":0`, `"same_album":false`, `"blocked_reason":"none"`, `"section":"plain"`} {
		var event diagnosticEvent
		require.Error(t, json.Unmarshal([]byte(`{"at":1,"endpoint":"quick","state":"response","build":1,`+field+`}`), &event), field)
	}
}

func TestDiagnosticStateSpecificFields(t *testing.T) {
	for _, fragment := range []string{
		`"endpoint":"detail","state":"album_detail_result"`,
		`"endpoint":"detail","state":"album_detail_request","http_status":200`,
		`"endpoint":"detail","state":"validation","blocked_reason":"none"`,
		`"endpoint":"detail","state":"actions_state","validation_failure":"membership"`,
		`"endpoint":"detail","state":"validation","validation_failure":"private"`,
		`"endpoint":"detail","state":"actions_state","blocked_reason":"private"`,
		`"endpoint":"list","build":1,"state":"cacheHit"`,
		`"endpoint":"list","build":1,"state":"cacheMiss"`,
		`"endpoint":"list","build":1,"state":"stale"`,
	} {
		var event diagnosticEvent
		require.Error(t, json.Unmarshal([]byte(`{"at":1,`+fragment+`}`), &event), fragment)
	}
}
