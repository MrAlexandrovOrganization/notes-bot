package webapp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"notes-bot/internal/stash"
)

const (
	stashID      = "9ac7e230-1818-4f69-a9b2-0fc7c9d73e40"
	stashOtherID = "0524c271-4afe-4134-a397-9a1196d26a7e"
	stashItem    = `{"id":"` + stashID + `","type":"video","content_type":"video/mp4","size":10,"created_at":"2026-09-11T12:15:10Z","updated_at":"2026-09-11T13:15:10Z","sent_at":"2023-08-01T10:12:34Z","indexed":false,"tags":null,"storage_path":"private","telegram_file_id":"private","ai_description_error":"private"}`
)

func TestStashMobileAccess(t *testing.T) {
	a := testApp(t)
	h := a.NewMobileRouter()
	login := mobileRequest(h, "POST", "/mobile/v1/session", "", `{"password":"s3cret"}`)
	var session map[string]string
	require.NoError(t, json.Unmarshal(login.Body.Bytes(), &session))
	token := session["token"]
	web := a.signSession(newSessionID(), time.Now().Add(time.Hour))
	for _, path := range []string{"timeline", "search", "image", "tags", "tags/update", stashID + "/file", stashID + "/preview"} {
		method := "POST"
		if path == "tags" || strings.HasPrefix(path, stashID+"/") {
			method = "GET"
		}
		for _, bad := range []string{"", web} {
			require.Equal(t, 401, mobileRequest(h, method, stashPath+path, bad, "").Code)
		}
		require.Equal(t, 503, mobileRequest(h, method, stashPath+path, token, "").Code)
		req := httptest.NewRequest(method, stashPath+path, nil)
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: web})
		res := httptest.NewRecorder()
		a.NewRouter().ServeHTTP(res, req)
		require.Equal(t, 404, res.Code)
	}
	require.Equal(t, 200, mobileRequest(h, "DELETE", "/mobile/v1/session", token, "").Code)
	require.Equal(t, 401, mobileRequest(h, "POST", stashPath+"search", token, "").Code)
	require.Equal(t, 401, mobileRequest(h, "POST", stashPath+"timeline", token, "").Code)
}

func stashRouter(t *testing.T, handler http.HandlerFunc) (http.Handler, string) {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.Header.Get("Cookie"))
		assert.Empty(t, r.Header.Get("Authorization"))
		w.Header().Set("Set-Cookie", "private")
		w.Header().Set("Content-Disposition", "private")
		handler(w, r)
	}))
	t.Cleanup(upstream.Close)
	a := testApp(t)
	core, logs := observer.New(zap.DebugLevel)
	a.Logger = zap.New(core)
	t.Cleanup(func() { require.Empty(t, logs.All()) })
	var err error
	a.Stash, err = stash.New(upstream.URL)
	require.NoError(t, err)
	return a.NewMobileRouter(), a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
}

func TestStashMobileSearch(t *testing.T) {
	h, token := stashRouter(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		assert.Equal(t, "GET", r.Method)
		switch r.URL.Path {
		case "/items/page":
			assert.Equal(t, "24", q.Get("limit"))
			if q.Get("q") == "кот дома" {
				assert.Equal(t, "мем,отпуск", q.Get("tags"))
				assert.Equal(t, "пёс", q.Get("exclude_tags"))
				assert.Equal(t, "24", q.Get("offset"))
				fmt.Fprint(w, `{"items":[`+stashItem+`],"total":25}`)
			} else {
				fmt.Fprint(w, `{"items":[],"total":0}`)
			}
		case "/similar":
			assert.Equal(t, "50", q.Get("limit"))
			assert.False(t, q.Has("offset"))
			switch {
			case q.Get("item") == stashOtherID:
				http.Error(w, "private", 409)
				return
			case q.Get("item") == stashID:
				fmt.Fprint(w, "["+stashItem+","+strings.Replace(stashItem, stashID, stashOtherID, 1)+"]")
				return
			case q.Get("q") == "облако":
				assert.Equal(t, "день", q.Get("tags"))
				assert.Equal(t, "ночь", q.Get("exclude_tags"))
			case q.Get("q") == "смысл":
			default:
				t.Error("unexpected semantic search")
			}
			fmt.Fprint(w, "["+stashItem+"]")
		default:
			t.Error("unexpected upstream route")
		}
	})
	post := func(query string, code int) stash.Page {
		t.Helper()
		w := mobileRequest(h, "POST", stashPath+"search", token, query)
		require.Equal(t, code, w.Code)
		require.NotContains(t, w.Body.String(), "private")
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		var p stash.Page
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &p))
		return p
	}
	page := post(`{"mode":"search","query":"кот  #мем дома #отпуск -#пёс","offset":24,"limit":24}`, 200)
	require.False(t, page.Similar)
	require.Equal(t, 25, page.Total)
	require.Len(t, page.Items, 1)
	require.Equal(t, "2023-08-01", page.Items[0].SentAt.Format(time.DateOnly))
	require.False(t, *page.Items[0].Indexed)
	require.NotNil(t, page.Items[0].Tags)
	require.True(t, post(`{"mode":"search","query":"облако #день -#ночь","limit":24}`, 200).Similar)
	require.True(t, post(`{"mode":"similar","query":"смысл","limit":24}`, 200).Similar)
	require.False(t, post(`{"mode":"search","query":"#день","limit":24}`, 200).Similar)
	require.False(t, post(`{"mode":"search","query":"конец","offset":24,"limit":24}`, 200).Similar)
	page = post(`{"mode":"item","item_id":"`+stashID+`","limit":24}`, 200)
	require.True(t, page.Similar)
	require.Equal(t, 1, page.Total)
	require.Equal(t, stashOtherID, page.Items[0].ID)
	post(`{"mode":"item","item_id":"`+stashOtherID+`","limit":24}`, 409)
	for _, bad := range []string{`{"mode":"item","item_id":"../","limit":1}`, `{"mode":"search","limit":101}`, `{"mode":"search","limit":1,"offset":-1}`, `{"mode":"similar","query":"#tag","limit":2}`, `{"mode":"search","host":"untrusted","limit":24}`} {
		post(bad, 400)
	}
}

func TestStashMobileImage(t *testing.T) {
	data := []byte{0xff, 0xd8, 0xff, 0xd9}
	h, token := stashRouter(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "/similar", r.RequestURI)
		assert.Equal(t, "50", r.FormValue("limit"))
		f, _, err := r.FormFile("image")
		if !assert.NoError(t, err) {
			return
		}
		defer f.Close()
		got, err := io.ReadAll(f)
		assert.NoError(t, err)
		assert.Equal(t, data, got)
		fmt.Fprint(w, "["+stashItem+"]")
	})
	post := func(b []byte, size int64, status int) {
		t.Helper()
		r := httptest.NewRequest("POST", stashPath+"image", bytes.NewReader(b))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "image/jpeg")
		r.ContentLength = size
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		require.Equal(t, status, w.Code)
		if status == 200 {
			require.Contains(t, w.Body.String(), `"similar":true`)
		}
	}
	post(data, 4, 200)
	post(data, stash.ImageLimit+1, 413)
	post([]byte("not jpeg"), 8, 415)
}

func TestStashMobileMedia(t *testing.T) {
	h, token := stashRouter(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.URL.RawQuery)
		switch r.URL.Path {
		case "/items/" + stashID + "/file":
			w.Header().Set("Content-Type", "video/mp4")
			http.ServeContent(w, r, "", time.Time{}, strings.NewReader("0123456789"))
		case "/items/" + stashID + "/preview":
			w.Header().Set("Content-Type", "image/jpeg")
			fmt.Fprint(w, "jpeg")
		case "/items/" + stashOtherID + "/preview":
			http.Redirect(w, r, "/private", 302)
		case "/items/" + stashOtherID + "/file":
			fmt.Fprint(w, "private ignored range")
		default:
			t.Error("unexpected redirect or route")
		}
	})
	get := func(path, br string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("GET", stashPath+path+"?ignore=1", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Cookie", "private")
		if br != "" {
			r.Header.Set("Range", br)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		require.Equal(t, status, w.Code)
		require.NotContains(t, w.Body.String(), "private")
		require.Empty(t, w.Header().Get("Set-Cookie"))
		require.Empty(t, w.Header().Get("Content-Disposition"))
		require.Empty(t, w.Header().Get("Location"))
		require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
		return w
	}
	w := get(stashID+"/file", "bytes=1-3", 206)
	require.Equal(t, "123", w.Body.String())
	require.Equal(t, "bytes 1-3/10", w.Header().Get("Content-Range"))
	require.Equal(t, "video/mp4", w.Header().Get("Content-Type"))
	require.Equal(t, "bytes */10", get(stashID+"/file", "bytes=10-", 416).Header().Get("Content-Range"))
	require.Equal(t, "jpeg", get(stashID+"/preview", "", 200).Body.String())
	require.Equal(t, "0123456789", get(stashID+"/file", "", 200).Body.String())
	get(stashID+"/file", "bytes=1-3,5-8", 400)
	get(stashOtherID+"/preview", "", 503)
	get(stashOtherID+"/file", "bytes=0-1", 503)
	get("unknown/file", "", 400)
}

func TestStashMobileRejectsIncompleteUpstream(t *testing.T) {
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`null`, 503}, {`{}`, 503}, {`{"total":1}`, 503}, {`{"items":[]}`, 503},
		{`{"items":null,"total":0}`, 503}, {`{"items":[],"total":null}`, 503},
		{`{"items":[],"total":1}`, 503}, {`{"items":[],"total":0}BAD`, 503},
		{`{"items":[],"total":0}{}`, 503}, {`{"items":[],"total":0}`, 200},
	} {
		t.Run(tc.body, func(t *testing.T) {
			h, token := stashRouter(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, tc.body) })
			r := mobileRequest(h, "POST", stashPath+"search", token, `{"mode":"search","limit":24}`)
			require.Equal(t, tc.status, r.Code)
			if tc.status == 503 {
				require.JSONEq(t, `{"error":503}`, r.Body.String())
			}
		})
	}
}

func TestStashMobileTimeline(t *testing.T) {
	// Two separate items sent across midnight in one album, recovered much later.
	const album = "2023-08-02T00:00:02+03:00"
	first := strings.Replace(stashItem, "2023-08-01T10:12:34Z", album, 1)
	first = strings.Replace(first, `"tags":null`, `"album_at":"`+album+`","tags":null`, 1)
	second := strings.Replace(first, stashID, stashOtherID, 1)
	second = strings.Replace(second, `"sent_at":"`+album+`"`, `"sent_at":"2023-08-01T23:59:58+03:00"`, 1)
	h, token := stashRouter(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "GET", r.Method)
		assert.Equal(t, "/items/timeline", r.URL.Path)
		q := r.URL.Query()
		assert.Equal(t, "1", q.Get("limit"))
		switch q.Get("cursor") {
		case "":
			assert.Len(t, q, 1)
			fmt.Fprint(w, `{"items":[`+first+`],"total":2,"next_cursor":"`+stashID+`","private":"hidden"}`)
		case stashID:
			assert.Len(t, q, 2)
			fmt.Fprint(w, `{"items":[`+second+`],"total":2,"next_cursor":""}`)
		default:
			t.Error("unexpected timeline cursor")
		}
	})
	post := func(cursor string) stash.TimelinePage {
		t.Helper()
		w := mobileRequest(h, "POST", stashPath+"timeline?ignore=1", token, `{"limit":1,"cursor":"`+cursor+`"}`)
		require.Equal(t, 200, w.Code)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		require.Empty(t, w.Header().Get("Set-Cookie"))
		require.NotContains(t, w.Body.String(), "private")
		require.Contains(t, w.Body.String(), `"next_cursor":`)
		require.Contains(t, w.Body.String(), `"similar":false`)
		var p stash.TimelinePage
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &p))
		require.Len(t, p.Items, 1)
		require.Equal(t, 2, p.Total)
		require.Equal(t, album, p.Items[0].AlbumAt.Format(time.RFC3339))
		require.False(t, *p.Items[0].Indexed)
		require.NotNil(t, p.Items[0].Tags)
		return p
	}
	page := post("")
	require.Equal(t, stashID, page.NextCursor)
	require.Equal(t, stashID, page.Items[0].ID)
	last := post(page.NextCursor)
	require.Empty(t, last.NextCursor)
	require.Equal(t, stashOtherID, last.Items[0].ID)
	require.Equal(t, "2023-08-01T23:59:58+03:00", last.Items[0].SentAt.Format(time.RFC3339))
}

func TestStashMobileTimelineValidation(t *testing.T) {
	h, token := stashRouter(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("invalid request reached Stash")
	})
	for _, body := range []string{
		`{}`, `{"limit":0}`, `{"limit":101}`, `{"limit":24,"offset":1}`,
		`{"limit":24,"cursor":"../page"}`, `{"limit":24,"cursor":"` + strings.ToUpper(stashID) + `"}`,
		`{"limit":24,"cursor":"` + stashID + `&limit=1"}`,
	} {
		w := mobileRequest(h, "POST", stashPath+"timeline", token, body)
		require.Equal(t, 400, w.Code)
		require.JSONEq(t, `{"error":400}`, w.Body.String())
	}
}

func TestStashMobileTimelineUpstream(t *testing.T) {
	for _, tc := range []struct {
		name, body   string
		cursor       string
		status, want int
	}{
		{"empty", `{"items":[],"total":0,"next_cursor":""}`, "", 200, 200},
		{"missing route", "private", "", 404, 503},
		{"invalid cursor", "private", stashID, 400, 400},
		{"deleted anchor", "private", stashID, 409, 409},
		{"legacy item", stashItem, "", 200, 503},
		{"legacy page", `{"items":[],"total":0}`, "", 200, 503},
		{"null cursor", `{"items":[],"total":0,"next_cursor":null}`, "", 200, 503},
		{"null items", `{"items":null,"total":0,"next_cursor":""}`, "", 200, 503},
		{"missing total", `{"items":[],"next_cursor":""}`, "", 200, 503},
		{"incomplete page", `{"items":[],"total":1,"next_cursor":""}`, "", 200, 503},
		{"duplicate", `{"items":[` + stashItem + `,` + stashItem + `],"total":2,"next_cursor":""}`, "", 200, 503},
		{"repeated anchor", `{"items":[` + stashItem + `],"total":2,"next_cursor":""}`, stashID, 200, 503},
		{"unexpected cursor", `{"items":[` + stashItem + `],"total":1,"next_cursor":"private"}`, "", 200, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, token := stashRouter(t, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "/items/timeline", r.URL.Path)
				assert.Equal(t, "24", r.URL.Query().Get("limit"))
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			})
			body := `{"limit":24}`
			if tc.cursor != "" {
				body = `{"limit":24,"cursor":"` + tc.cursor + `"}`
			}
			w := mobileRequest(h, "POST", stashPath+"timeline", token, body)
			require.Equal(t, tc.want, w.Code)
			if tc.want == 200 {
				require.JSONEq(t, `{"items":[],"total":0,"next_cursor":"","similar":false}`, w.Body.String())
			} else {
				require.JSONEq(t, fmt.Sprintf(`{"error":%d}`, tc.want), w.Body.String())
			}
		})
	}
}

func TestStashMobileTimelineLegacyAndCursor(t *testing.T) {
	legacy := strings.Replace(stashItem, `"sent_at":"2023-08-01T10:12:34Z",`, "", 1)
	for _, tc := range []struct {
		name, next string
		want       int
	}{
		{"legacy item without date", stashID, 200},
		{"missing continuation", "", 503},
		{"wrong continuation", stashOtherID, 503},
		{"invalid continuation", "../", 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, token := stashRouter(t, func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, `{"items":[`+legacy+`],"total":2,"next_cursor":"`+tc.next+`"}`)
			})
			w := mobileRequest(h, "POST", stashPath+"timeline", token, `{"limit":1}`)
			require.Equal(t, tc.want, w.Code)
			require.NotContains(t, w.Body.String(), "sent_at")
			require.NotContains(t, w.Body.String(), "album_at")
			if tc.want == 200 {
				require.Contains(t, w.Body.String(), `"created_at":"2026-09-11T12:15:10Z"`)
			}
		})
	}
}
