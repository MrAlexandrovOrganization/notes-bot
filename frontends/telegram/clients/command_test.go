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
	for _, tc := range []struct {
		clock string
		valid bool
	}{{"09:30", true}, {"09:30$", false}, {"28:00", false}} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct{ Format struct{ Type string } }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Format.Type != "object" {
				http.Error(w, "missing schema", 400)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"message": map[string]string{"content": `{"kind":"reminder","title":"Чай","day":"tomorrow","time":"` + tc.clock + `"}`}})
		}))
		client := &LLMClient{baseURL: server.URL, http: server.Client(), model: "test"}
		draft, err := client.Command(t.Context(), "Пни меня про чай", time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC))
		server.Close()
		if tc.valid {
			require.NoError(t, err)
			require.Equal(t, "2027-01-01", draft.Date)
			require.Equal(t, "ollama:test:v1", draft.Recognizer)
		} else {
			require.Error(t, err)
		}
	}
}
