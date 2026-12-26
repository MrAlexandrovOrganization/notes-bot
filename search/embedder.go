package search

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"notes-bot/internal/telemetry"
)

// ErrEmbedderUnavailable is returned when Ollama is unreachable or returns a
// non-2xx status. Callers can compare with errors.Is to fall back gracefully.
var ErrEmbedderUnavailable = errors.New("embedder unavailable")

// Embedder issues embedding requests against Ollama /api/embed.
type Embedder struct {
	baseURL string
	model   string
	dim     int
	http    *http.Client
}

// NewEmbedder builds an embedder targeting Ollama at host:port with the given model.
// The dim parameter is the expected vector dimension; returned vectors that do
// not match are rejected as an error.
func NewEmbedder(host, port, model string, dim int) *Embedder {
	// The configured Ollama service handles private queries and note text.
	// Keep direct connections, independent of proxy environment variables.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &Embedder{
		baseURL: fmt.Sprintf("http://%s:%s", host, port),
		model:   model,
		dim:     dim,
		http: &http.Client{
			// A CPU model can take over 30 seconds to load on a cold worker.
			// Frontends independently bound readiness probes and search capacity.
			Timeout:       90 * time.Second,
			Transport:     otelhttp.NewTransport(transport),
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

type ollamaEmbedRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type ollamaEmbedResponse struct {
	Embeddings [][]float32 `json:"embeddings"`
}

// Embed sends the inputs as a batch to /api/embed and returns one vector per
// input in the same order. The metrics counter (if non-nil) is incremented per
// batch call (not per input) so it matches Ollama's billing model.
func (e *Embedder) Embed(ctx context.Context, inputs []string, metrics *Metrics) (out [][]float32, err error) {
	ctx, span := telemetry.StartSpan(ctx)
	defer span.End()

	if len(inputs) == 0 {
		return nil, nil
	}
	started := time.Now()
	defer func() {
		metrics.recordEmbed(ctx, inputs, time.Since(started), err)
	}()

	body, err := json.Marshal(ollamaEmbedRequest{Model: e.model, Input: inputs})
	if err != nil {
		return nil, fmt.Errorf("marshal embed request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.baseURL+"/api/embed", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create embed request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := e.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrEmbedderUnavailable, err.Error())
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		// The upstream error body may echo a private input into gRPC or logs.
		return nil, fmt.Errorf("%w: status %d", ErrEmbedderUnavailable, resp.StatusCode)
	}

	var response ollamaEmbedResponse
	if err := json.NewDecoder(resp.Body).Decode(&response); err != nil {
		return nil, fmt.Errorf("decode embed response: %w", err)
	}
	if len(response.Embeddings) != len(inputs) {
		return nil, fmt.Errorf("embedder returned %d vectors for %d inputs", len(response.Embeddings), len(inputs))
	}
	for i, v := range response.Embeddings {
		if len(v) != e.dim {
			return nil, fmt.Errorf("embedder returned dim=%d, expected %d (input %d)", len(v), e.dim, i)
		}
	}
	return response.Embeddings, nil
}

// EmbedOne is a convenience wrapper around Embed for single-input callers (e.g. queries).
func (e *Embedder) EmbedOne(ctx context.Context, input string, metrics *Metrics) ([]float32, error) {
	vs, err := e.Embed(ctx, []string{input}, metrics)
	if err != nil {
		return nil, err
	}
	return vs[0], nil
}
