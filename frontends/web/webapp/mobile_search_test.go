package webapp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"notes-bot/frontends/telegram/clients"
)

// FindNotes succeeds independently of a missing/cold semantic worker.
type unavailableSemanticSearch struct {
	*fakeSearch
	calls  int
	budget time.Duration
}

func (s *unavailableSemanticSearch) SearchSemantic(ctx context.Context, query string, limit int) ([]*clients.SearchHit, error) {
	s.calls++
	deadline, _ := ctx.Deadline()
	s.budget = time.Until(deadline)
	return nil, status.Error(codes.Unavailable, "private upstream text")
}

func TestMobileSearchIsolation(t *testing.T) {
	a := testApp(t)
	s := &unavailableSemanticSearch{fakeSearch: &fakeSearch{byContent: []*clients.SearchHit{{Relpath: "A.md", Name: "Прогулка"}}}}
	core := newFakeCore()
	core.dirs[""] = []clients.DirEntry{{Relpath: "A.md"}}
	a.Core = core
	a.Search = s
	router := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	const path = "/mobile/v1/search"
	require.Equal(t, 401, mobileRequest(router, "POST", path, "", `{"query":"маяк"}`).Code)
	for _, raw := range []string{`{}`, `{"query":" "}`, `{"query":"a\nb"}`, `{"query":"` + strings.Repeat("ё", 301) + `"}`, `{"query":"ok","extra":true}`, `{"query":"ok"}{}`} {
		require.Equal(t, 400, mobileRequest(router, "POST", path, token, raw).Code)
	}
	for _, q := range []string{`"прогулка"`, "чай -кофе", "прогулка OR школа", "#дом", "2026-03-01", "ZX-91482"} {
		body, err := json.Marshal(map[string]string{"query": q})
		require.NoError(t, err)
		rec := mobileRequest(router, "POST", path, token, string(body))
		require.Equal(t, 200, rec.Code)
		require.Contains(t, rec.Body.String(), `"semantic_available":true`)
	}
	require.Zero(t, s.calls)
	body := `{"query":"` + strings.Repeat("ё", 300) + `"}`
	rec := mobileRequest(router, "POST", path, token, body)
	require.Equal(t, 200, rec.Code)
	require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	require.Contains(t, rec.Body.String(), `"semantic_available":false`)
	require.Contains(t, rec.Body.String(), `"Relpath":"A.md"`)
	require.NotContains(t, rec.Body.String(), "private upstream")
	require.Equal(t, 1, s.calls)
	require.Positive(t, s.budget)
	require.LessOrEqual(t, s.budget, 3*time.Second)
	s.err = status.Error(codes.Unavailable, "private upstream text")
	rec = mobileRequest(router, "POST", path, token, body)
	require.Equal(t, 503, rec.Code)
	require.NotContains(t, rec.Body.String(), "private upstream")
	a.Search = nil
	require.Equal(t, 503, mobileRequest(router, "POST", path, token, body).Code)
}

func TestMobileSearchStalePaths(t *testing.T) {
	a := testApp(t)
	core := newFakeCore()
	core.dirs[""] = []clients.DirEntry{{Relpath: "old.md", IsDir: true}, {Relpath: "A.md"}}
	core.dirs["diary"] = []clients.DirEntry{{Relpath: "diary/B.md"}}
	a.Core = core
	a.Search = &fakeSearch{
		byContent: []*clients.SearchHit{{Relpath: "missing.md"}, {Relpath: "A.md"}, {Relpath: "old.md"}},
		semantic:  []*clients.SearchHit{{Relpath: "deleted/C.md"}, {Relpath: "diary/B.md"}, {Relpath: "A.md"}, {Relpath: "diary/B.md"}},
	}
	router := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	const body = `{"query":"маяк"}`
	rec := mobileRequest(router, "POST", "/mobile/v1/search", token, body)
	require.Equal(t, 200, rec.Code)
	var got struct{ Hits []mobileNoteHit }
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.Len(t, got.Hits, 2)
	require.Equal(t, "A.md", got.Hits[0].Relpath)
	require.False(t, got.Hits[0].SemanticOnly)
	require.Equal(t, "diary/B.md", got.Hits[1].Relpath)
	require.True(t, got.Hits[1].SemanticOnly)

	core.err = status.Error(codes.NotFound, "deleted directory")
	rec = mobileRequest(router, "POST", "/mobile/v1/search", token, body)
	require.Equal(t, 200, rec.Code)
	require.Contains(t, rec.Body.String(), `"hits":[]`)
	core.err = status.Error(codes.Unavailable, "private upstream text")
	rec = mobileRequest(router, "POST", "/mobile/v1/search", token, body)
	require.Equal(t, 503, rec.Code)
	require.NotContains(t, rec.Body.String(), "private upstream")
}
