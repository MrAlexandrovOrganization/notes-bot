package webapp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"notes-bot/internal/learning"
)

func TestLearningMobileOnly(t *testing.T) {
	a := testApp(t)
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	const path = "/mobile/v1/learning"
	for _, tc := range []struct{ method, path string }{{"GET", path}, {"POST", path + "/import"}, {"POST", path + "/rate"}} {
		require.Equal(t, 401, mobileRequest(a.NewMobileRouter(), tc.method, tc.path, "", "").Code)
		require.Equal(t, 503, mobileRequest(a.NewMobileRouter(), tc.method, tc.path, token, "").Code)
		request := httptest.NewRequest(tc.method, tc.path, nil)
		request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: a.signSession(newSessionID(), time.Now().Add(time.Hour))})
		recorder := httptest.NewRecorder()
		a.NewRouter().ServeHTTP(recorder, request)
		require.Contains(t, []int{403, 404, 405}, recorder.Code)
	}
}

func TestLearningAnkiImport(t *testing.T) {
	dsn := os.Getenv("TEST_LEARNING_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_LEARNING_DATABASE_URL to an isolated database")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	defer pool.Close()
	a := testApp(t)
	a.Learning = learning.New(pool, time.Now().UnixNano())
	require.NoError(t, a.Learning.Migrate(ctx))
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	router := a.NewMobileRouter()
	request := func(path, body string, status int) string {
		method := "POST"
		if path == "" {
			method = "GET"
		}
		w := mobileRequest(router, method, "/mobile/v1/learning"+path, token, body)
		require.Equal(t, status, w.Code, w.Body.String())
		return w.Body.String()
	}
	upload := func(name string) string {
		data, err := os.ReadFile("../../../internal/apkg/testdata/" + name + ".apkg")
		require.NoError(t, err)
		return request("/import", string(data), 200)
	}
	require.JSONEq(t, "[]", request("", "", 200))
	require.JSONEq(t, `{"total":4,"changed":4}`, upload("basic"))
	require.JSONEq(t, `{"total":4,"changed":0}`, upload("basic-legacy"))
	const grade = `{"key":"00000000-0000-4000-8000-000000000001","id":"notesQC000","grade":"good","revision":0}`
	first := request("/rate", grade, 200)
	require.JSONEq(t, first, request("/rate", grade, 200))
	var receipt learning.Receipt
	require.NoError(t, json.Unmarshal([]byte(first), &receipt))
	require.Equal(t, 1, receipt.Revision)
	require.Greater(t, receipt.Due, time.Now().Unix())
	require.JSONEq(t, `{"total":1,"changed":1}`, upload("update"))
	require.JSONEq(t, `{"total":1,"changed":0}`, upload("update"))
	before := request("", "", 200)
	require.NotContains(t, request("/import", "bad private data", 422), "private")
	require.JSONEq(t, before, request("", "", 200))
	var cards []learning.Entry
	require.NoError(t, json.Unmarshal([]byte(before), &cards))
	require.Len(t, cards, 4)
	index := func(cards []learning.Entry) map[string]learning.Entry {
		out := map[string]learning.Entry{}
		for _, card := range cards {
			out[card.ID] = card
		}
		return out
	}
	original := index(cards)
	require.Equal(t, "Обновлённое объяснение", original["notesQC000"].Back)
	require.Equal(t, receipt.Progress, original["notesQC000"].Progress)
	require.JSONEq(t, `{"total":8,"changed":8}`, upload("mixed"))
	const reverse = `{"key":"00000000-0000-4000-8000-000000000002","id":"anki 1 notesRev01","grade":"again","revision":0}`
	reverseReceipt := request("/rate", reverse, 200)
	require.JSONEq(t, `{"total":8,"changed":0}`, upload("mixed-legacy"))
	require.JSONEq(t, reverseReceipt, request("/rate", reverse, 200))
	for _, name := range []string{"image", "audio"} {
		require.JSONEq(t, `{"total":1,"changed":1}`, upload(name))
		require.JSONEq(t, `{"total":1,"changed":0}`, upload(name+"-legacy"))
	}
	data := request("", "", 200)
	require.NoError(t, json.Unmarshal([]byte(data), &cards))
	require.Len(t, cards, 14)
	stored := index(cards)
	for id, card := range original {
		require.Equal(t, card, stored[id])
	}
	require.Equal(t, 1, stored["anki 1 notesRev01"].Revision)
	require.Zero(t, stored["notesRev01"].Revision)
	for id, mime := range map[string]string{"notesImg01": "image/png", "notesAud01": "audio/wav"} {
		require.Len(t, stored[id].Media, 1)
		item := stored[id].Media[0]
		require.Equal(t, "front", item.Side)
		require.Equal(t, mime, item.MIME)
		require.NotEmpty(t, item.Data)
	}
	var legacy []struct {
		ID       string
		Front    string
		Back     string
		Revision int
	}
	require.NoError(t, json.Unmarshal([]byte(data), &legacy))
	for _, c := range legacy {
		require.NotEmpty(t, c.Front)
		require.NotEmpty(t, c.Back)
	}
	a.Learning = learning.New(pool, time.Now().UnixNano())
	require.JSONEq(t, "[]", request("", "", 200))
}
