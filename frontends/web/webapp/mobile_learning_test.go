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
	for _, card := range cards {
		if card.ID == "notesQC000" {
			require.Equal(t, "Обновлённое объяснение", card.Back)
			require.Equal(t, receipt.Progress, card.Progress)
			return
		}
	}
	t.Fatal("missing updated card")
}
