package webapp

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"notes-bot/internal/galleryreview"
)

func TestGalleryTopicsMobile(t *testing.T) {
	const endpoint = "/mobile/v1/review/gallery/tags"
	router, check := galleryExchanges(t, "tags")
	encode := func(value any) string {
		b, err := json.Marshal(value)
		require.NoError(t, err)
		return string(b)
	}
	require.Equal(t, 401, mobileRequest(router, "GET", endpoint, "", "").Code)
	require.Equal(t, 401, mobileRequest(router, "POST", endpoint+"/update", "", "{}").Code)
	popular := coverageExchange{"GET", "?q=", "", 200, `{"tags":["Кофе"]}`}
	for _, suffix := range []string{"", "?q=", "?q=%23"} {
		check(suffix, "", popular, 200)
	}
	check("?q="+url.QueryEscape("#A &  Б"), "", coverageExchange{"GET", "?q=" + url.QueryEscape("A & Б"), "", 200, `{"tags":[]}`}, 200)
	for _, suffix := range []string{"?q=x&q=y", "?other=1", "?q=x&other=1", "?q=%23%23a", "?q=%FF", "?q=%EF%BF%BD", "?q=%0A", "?q=" + strings.Repeat("x", 49)} {
		check(suffix, "", coverageExchange{method: "GET"}, 400)
	}
	labels := make([]string, 51)
	for i := range labels {
		labels[i] = fmt.Sprintf("Тема %d", i)
	}
	for _, reply := range []string{`{}`, `{"tags":null}`, `{"tags":["А","а"]}`, encode(galleryreview.TopicSuggestions{Tags: labels})} {
		check("", "", coverageExchange{"GET", "?q=", "", 200, reply}, 503)
	}
	req := galleryreview.UpdateTags{RequestID: uuid.NewString(), Add: labels[:50], Remove: []string{}}
	out := galleryreview.UpdatedTags{Count: 128}
	for i := range 128 {
		id := fmt.Sprintf("%064x", i+1)
		req.Photos = append(req.Photos, galleryreview.PhotoRevision{ID: id, Revision: strings.Repeat("a", 64)})
		out.Photos = append(out.Photos, galleryreview.PhotoTopics{ID: id, TopicTags: labels, TagRevision: strings.Repeat("c", 64)})
	}
	const update = "/update"
	send := func(body string, status int, reply string, want int) {
		t.Helper()
		check(update, body, coverageExchange{"POST", update, body, status, reply}, want)
	}
	// A retry has the same UUID and payload, but the live reply may change.
	full := encode(req)
	send(full, 200, encode(out), 200)
	out.Photos[0].TopicTags = []string{}
	out.Photos[0].TagRevision = strings.Repeat("f", 64)
	send(full, 200, encode(out), 200)
	send(full, 409, "no private details", 409)
	out.Photos[0].ID = out.Photos[1].ID
	send(full, 200, encode(out), 503)
	req.Photos[1].ID = req.Photos[0].ID
	send(encode(req), 0, "", 400)
	req.Photos[1].ID = out.Photos[1].ID
	req.Add = labels
	send(encode(req), 0, "", 400)
	req.Add = []string{}
	req.Remove = labels
	send(encode(req), 0, "", 400)
	req.Add = []string{"Чай"}
	req.Remove = []string{"Кофе"}
	req.Photos = append(req.Photos, galleryreview.PhotoRevision{ID: strings.Repeat("e", 64), Revision: strings.Repeat("a", 64)})
	send(encode(req), 0, "", 400)
	req.Photos = req.Photos[:1]
	out.Count = 1
	out.Photos = out.Photos[:1]
	out.Photos[0].ID = req.Photos[0].ID
	out.Photos[0].TopicTags = req.Add
	payload := encode(req)
	reply := encode(out)
	check(update, strings.Replace(payload, "Чай", " #Чай ", 1), coverageExchange{"POST", update, payload, 200, reply}, 200)
	check(update+"?q=x", payload, coverageExchange{method: "POST"}, 400)
	for _, bad := range []string{
		`{"count":1}`,
		strings.Replace(reply, `"count":1`, `"count":2`, 1),
		strings.Replace(reply, req.Photos[0].ID, strings.Repeat("e", 64), 1),
		strings.Replace(reply, out.Photos[0].TagRevision, "bad", 1),
		strings.Replace(reply, `["Чай"]`, `null`, 1),
	} {
		send(payload, 200, bad, 503)
	}
	for _, pair := range [][2]string{
		{req.RequestID, uuid.Nil.String()}, {req.Photos[0].Revision, "bad"}, {req.Photos[0].ID, "bad"},
		{`"id":`, `"id":"bad","id":`}, {`"add":`, `"add":[],"add":`}, {`"add":`, `"ADD":`},
		{`,"remove":["Кофе"]`, ""}, {`["Кофе"]`, `null`}, {`["Чай"]`, `["Чай","чаЙ"]`},
		{"Кофе", "#чай"}, {"Кофе", "##x"}, {"Кофе", "�"}, {"Чай", strings.Repeat("a", 49)}, {"Чай", `a\nb`},
		{`["Чай"],"remove":["Кофе"]`, `[],"remove":[]`},
	} {
		raw := strings.Replace(payload, pair[0], pair[1], 1)
		require.NotEqual(t, payload, raw)
		send(raw, 0, "", 400)
	}
}
