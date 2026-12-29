package webapp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"notes-bot/internal/galleryreview"
)

func TestGallerySearchMobile(t *testing.T) {
	a := testApp(t)
	id := strings.Repeat("b", 64)
	field := galleryreview.Assignment{State: "later", Revision: strings.Repeat("a", 64), Values: []string{}, IDs: []string{}}
	photo := galleryreview.Photo{ID: id, People: field, Places: field, Tags: []string{"Маяк"}}
	photo.Places.State = "inapplicable"
	secret := strings.Repeat("X", 48)
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Host != "photos.test" || r.Header.Get("Authorization") != "Bearer "+secret || r.Header.Get("Cookie") != "" ||
			r.Method != "POST" || r.RequestURI != "/api/notes/search" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("lost service authentication or routed a private query outside its POST body")
		}
		var q galleryreview.SearchRequest
		if json.NewDecoder(r.Body).Decode(&q) != nil {
			t.Error("invalid upstream request")
		}
		reply := galleryreview.SearchPage{Photos: []galleryreview.Photo{photo}}
		switch q.Query {
		case "people", "places", "tags":
			if q.Category != q.Query {
				t.Error("lost category")
			}
			reply.Photos[0].TopicTags = &[]string{}
			reply.Photos[0].TagRevision = id
		case "Маяк":
			if q.Limit != 36 || q.SimilarID != "" {
				t.Error("wrong defaults")
			}
		case "":
			if q.Limit != 1 || q.SimilarID == "" {
				t.Error("invalid photo query")
			}
			reply.SemanticAvailable = true
		case "absent":
			http.Error(w, secret, 404)
			return
		case "pending":
			http.Error(w, secret, 409)
			return
		case "denied":
			http.Error(w, secret, 401)
			return
		case "duplicate":
			reply.Photos = append(reply.Photos, photo)
		case "bad":
			reply.Photos[0].ID = "invalid"
		case "badState":
			reply.Photos[0].People.State = "selected"
		case "missingFlag":
			_, _ = w.Write([]byte(`{"photos":[]}`))
			return
		default:
			t.Error("unexpected request")
		}
		_ = json.NewEncoder(w).Encode(reply)
	}))
	defer upstream.Close()
	var err error
	a.Gallery, err = galleryreview.New(strings.TrimPrefix(upstream.URL, "http://"), "photos.test", secret)
	require.NoError(t, err)
	router := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	const path = "/mobile/v1/review/gallery/search"
	post := func(body string, status int) string {
		t.Helper()
		res := mobileRequest(router, "POST", path, token, body)
		require.Equal(t, status, res.Code, body)
		require.Equal(t, "no-store", res.Header().Get("Cache-Control"))
		require.NotContains(t, res.Body.String(), secret)
		return res.Body.String()
	}
	require.Equal(t, 401, mobileRequest(router, "POST", path, "", `{"query":"Маяк"}`).Code)
	for _, raw := range []string{`{}`, `{"unknown":"q"}`, `{"query":"  "}`, `{"query":"q","similar_id":"` + id + `"}`, `{"query":"a\nb"}`, `{"query":"q","limit":61}`, `{"similar_id":"../photos"}`, `{"query":"` + strings.Repeat("ё", 301) + `"}`, `{}{}`} {
		post(raw, 400)
	}
	for _, raw := range []string{
		`{"query":"x","category":"other"}`, `{"query":"x","category":""}`,
		`{"query":"x","category":null}`, `{"query":"x","category":"tags","category":"places"}`,
		`{"similar_id":"` + id + `","category":"people"}`,
	} {
		post(raw, 400)
	}
	require.Zero(t, calls.Load())
	for _, category := range []string{"people", "places", "tags"} {
		body := post(`{"query":"`+category+`","category":"`+category+`"}`, 200)
		require.Contains(t, body, `"topic_tags":[]`)
		require.Contains(t, body, `"tag_revision":"`+id+`"`)
	}
	result := post(`{"query":" Маяк "}`, 200)
	require.Contains(t, result, `"semantic_available":false`)
	require.Contains(t, result, `"state":"later"`)
	require.Contains(t, result, `"state":"inapplicable"`)
	require.Contains(t, post(`{"similar_id":"`+strings.Repeat("c", 64)+`","limit":1}`, 200), `"semantic_available":true`)
	post(`{"similar_id":"`+id+`","limit":1}`, 503)
	for q, status := range map[string]int{"pending": 409, "absent": 404, "denied": 503, "duplicate": 503, "bad": 503, "badState": 503, "missingFlag": 503} {
		post(`{"query":"`+q+`"}`, status)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = a.Gallery.Search(ctx, galleryreview.SearchRequest{Query: "Маяк"})
	require.ErrorIs(t, err, galleryreview.ErrUnavailable)
}
