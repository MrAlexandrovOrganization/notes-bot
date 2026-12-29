package webapp

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"notes-bot/internal/stash"
)

func TestStashMobileTagSuggestions(t *testing.T) {
	replies := make(chan string, 1)
	h, token := stashRouter(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/items/tags", r.URL.Path)
		assert.Len(t, r.URL.Query(), 1)
		if strings.Contains(r.RequestURI, "&") {
			t.Error("unexpected query separator")
		}
		assert.Contains(t, []string{"", "Летний парк & лес"}, r.URL.Query().Get("q"))
		select {
		case reply := <-replies:
			fmt.Fprint(w, reply)
		default:
			t.Error("unexpected request")
		}
	})
	get := func(q, reply string, status int) {
		t.Helper()
		if reply != "" {
			replies <- reply
		}
		res := mobileRequest(h, "GET", stashPath+"tags"+q, token, "")
		require.Equal(t, status, res.Code, q)
		require.Empty(t, replies)
		require.Equal(t, "no-store", res.Header().Get("Cache-Control"))
		require.NotContains(t, res.Body.String(), "private")
		if status == 200 {
			require.JSONEq(t, `{"tags":["Летний парк"]}`, res.Body.String())
		}
	}
	for _, q := range []string{"", "?q=", "?q=%23", "?q=" + url.QueryEscape("#Летний  парк & лес")} {
		get(q, `{"tags":["Летний парк"],"storage_path":"private"}`, 200)
	}
	for _, q := range []string{"?q=x&q=y", "?q=a&other=x", "?q=%0A", "?q=abc,def", "?q=%FF", "?q=" + strings.Repeat("x", 49)} {
		get(q, "", 400)
	}
	for _, body := range []string{`{}`, `{"tags":null}`, `{"tags":[` + strings.Repeat(`"x",`, 50) + `"y"]}`} {
		get("", body, 503)
	}
}

func TestStashMobileTagsUpdate(t *testing.T) {
	const version = "2026-10-11T12:06:57.123456789+03:00"
	const latest = "2026-10-11T09:06:57.123456790Z"
	const path = stashPath + "tags/update"
	type step struct {
		payload, body string
		status        int
	}
	steps := make(chan step, 1)
	h, token := stashRouter(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "/items/tags/update", r.RequestURI)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
		select {
		case next := <-steps:
			data, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.JSONEq(t, next.payload, string(data))
			w.WriteHeader(next.status)
			fmt.Fprint(w, next.body)
		default:
			t.Error("unexpected upstream call")
		}
	})
	encode := func(v any) string {
		raw, err := json.Marshal(v)
		require.NoError(t, err)
		return string(raw)
	}
	send := func(payload string, status int, body string, want int) {
		t.Helper()
		if status != 0 {
			steps <- step{payload, body, status}
		}
		res := mobileRequest(h, "POST", path, token, payload)
		require.Equal(t, want, res.Code)
		require.Empty(t, steps)
		require.Equal(t, "no-store", res.Header().Get("Cache-Control"))
		require.NotContains(t, res.Body.String(), "private")
		if want == 200 {
			require.JSONEq(t, strings.ReplaceAll(body, `,"file":"private"`, ""), res.Body.String())
		}
	}
	req := stash.TagUpdate{Add: []string{"#Летний парк"}, Remove: []string{"Чай"}}
	var reply stash.TagResult
	for i := range 128 {
		id := fmt.Sprintf("00000000-0000-4000-8000-%012x", i)
		req.Items = append(req.Items, stash.TagVersion{ID: id, UpdatedAt: version})
		reply.Items = append(reply.Items, stash.ItemTags{TagVersion: stash.TagVersion{ID: id, UpdatedAt: latest}, Tags: []string{"старый,тег", "Летний парк", strings.Repeat("a", 60)}})
	}
	payload := encode(req)
	body := strings.Replace(encode(reply), `"tags":`, `"file":"private","tags":`, 1)
	send(payload, 200, body, 200)
	send(payload, 409, "private", 409)
	send(payload, 502, "private", 503)
	send(payload, 200, `{"items":[]}`, 503)
	send(payload, 200, strings.Replace(body, req.Items[0].ID, req.Items[1].ID, 1), 503)
	send(payload, 200, strings.Replace(body, latest, "2026-10-11T09:06:57.123456788Z", 1), 503)
	send(payload, 200, strings.Replace(body, latest, "bad", 1), 503)
	send(payload, 200, strings.Replace(body, `"tags":`, `"unknown":`, 1), 503)
	require.Equal(t, 400, mobileRequest(h, "POST", path+"?x=1", token, payload).Code)
	send(strings.Replace(payload, req.Items[0].ID, req.Items[1].ID, 1), 0, "", 400)
	req.Items = append(req.Items, stash.TagVersion{ID: stashID, UpdatedAt: version})
	send(encode(req), 0, "", 400)
	req.Items = req.Items[:1]
	payload = encode(req)
	for _, change := range [][2]string{
		{req.Items[0].ID, uuid.Nil.String()}, {req.Items[0].ID, "bad"}, {version, "2026-02-31T12:00:00Z"},
		{version, "2026-10-11T12:06:57.1234567891Z"}, {version, "2026-10-11T12:06:57.1+25:00"},
		{`"id":`, `"id":"bad","id":`}, {`"items":`, `"items":[],"items":`}, {`"remove":`, `"REMOVE":`},
		{`,"remove":["Чай"]`, ""}, {`["Чай"]`, "null"}, {"Чай", "летний   ПАРК"}, {"Чай", "##Зима"},
		{"Чай", "a,b"}, {"Чай", strings.Repeat("a", 49)}, {"Чай", `abc\n`},
		{`["Чай"]`, `["Чай","чай"]`}, {`["#Летний парк"],"remove":["Чай"]`, `[],"remove":[]`},
	} {
		bad := strings.Replace(payload, change[0], change[1], 1)
		require.NotEqual(t, payload, bad)
		send(bad, 0, "", 400)
	}
	req.Add = []string{}
	for i := range 50 {
		req.Remove = append(req.Remove, fmt.Sprint(i))
	}
	send(encode(req), 0, "", 400)
	req.Remove = req.Remove[:50]
	reply.Items = reply.Items[:1]
	reply.Items[0].Tags = []string{}
	send(encode(req), 200, encode(reply), 200)
}

func TestStashMobileQuotedTagSearch(t *testing.T) {
	h, token := stashRouter(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		assert.Equal(t, "Летний парк,мем", q.Get("tags"))
		assert.Equal(t, `Магазин "Роза"`, q.Get("exclude_tags"))
		switch r.URL.Path {
		case "/items/page":
			fmt.Fprint(w, `{"items":[],"total":0}`)
		case "/similar":
			assert.Equal(t, "кот дома", q.Get("q"))
			fmt.Fprint(w, `[]`)
		default:
			t.Error("unknown path")
		}
	})
	post := func(q string, status int) {
		t.Helper()
		payload, err := json.Marshal(stash.Search{Mode: "search", Limit: 24, Query: q})
		require.NoError(t, err)
		require.Equal(t, status, mobileRequest(h, "POST", stashPath+"search", token, string(payload)).Code)
	}
	const filters = `#"Летний парк" #мем -#"Магазин \"Роза\""`
	post(filters, 200)
	post("кот "+filters+" дома", 200)
	for _, q := range []string{`#""`, `#"две части`, `#"a,b"`, `-#"abc"suffix`, `#"\ud800"`} {
		post(q, 400)
	}
}
