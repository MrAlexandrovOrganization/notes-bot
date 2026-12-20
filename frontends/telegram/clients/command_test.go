package clients

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCommandStructuredOutput(t *testing.T) {
	now := time.Date(2027, 1, 1, 4, 0, 0, 0, time.FixedZone("MSK", 3*3600))
	for _, tc := range []struct {
		text, kind, day, clock, wantDate string
	}{
		{"Пни меня завтра про чай", "reminder", "tomorrow", "09:30", "2027-01-01"},
		{"Пни меня про чай", "reminder", "today", "05:00", "2027-01-01"},
		{"Купить завтра чай", "task", "tomorrow", "", "2027-01-01"},
		{"Купить сегодня чай", "task", "today", "", "2026-12-31"},
		{"Пни меня про чай", "reminder", "tomorrow", "09:30$", ""},
		{"Пни меня про чай", "reminder", "tomorrow", "28:00", ""},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct{ Format struct{ Type string } }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Format.Type != "object" {
				http.Error(w, "missing schema", 400)
				return
			}
			content, _ := json.Marshal(map[string]string{"kind": tc.kind, "title": "Чай", "day": tc.day, "time": tc.clock})
			_ = json.NewEncoder(w).Encode(map[string]any{"message": map[string]string{"content": string(content)}})
		}))
		client := &LLMClient{baseURL: server.URL, http: server.Client(), model: "test"}
		draft, err := client.Command(t.Context(), tc.text, now, 7)
		server.Close()
		if tc.wantDate != "" {
			require.NoError(t, err)
			require.Equal(t, tc.wantDate, draft.Date, tc.text)
			require.Equal(t, "ollama:test:v1", draft.Recognizer)
		} else {
			require.Error(t, err)
		}
	}
}
