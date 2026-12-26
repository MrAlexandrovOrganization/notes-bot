package search

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestEmbedderPrivateRequests(t *testing.T) {
	const secret = "synthetic private input"
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("private input redirected") }))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req ollamaEmbedRequest
		if r.Method != "POST" || r.URL.RequestURI() != "/api/embed" || json.NewDecoder(r.Body).Decode(&req) != nil || req.Model != "model" || len(req.Input) != 1 {
			t.Error("unexpected request")
			return
		}
		switch req.Input[0] {
		case "redirect":
			http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
		case secret:
			http.Error(w, secret, http.StatusBadGateway)
		default:
			_, _ = w.Write([]byte(`{"embeddings":[[0,1]]}`))
		}
	}))
	defer server.Close()
	host, port, err := net.SplitHostPort(server.Listener.Addr().String())
	require.NoError(t, err)
	e := NewEmbedder(host, port, "model", 2)
	require.Equal(t, 90*time.Second, e.http.Timeout)
	vector, err := e.EmbedOne(t.Context(), "ok", nil)
	require.NoError(t, err)
	require.Equal(t, []float32{0, 1}, vector)
	for _, input := range []string{"redirect", secret} {
		_, err = e.EmbedOne(t.Context(), input, nil)
		require.ErrorIs(t, err, ErrEmbedderUnavailable)
		require.NotContains(t, err.Error(), secret)
	}
}
