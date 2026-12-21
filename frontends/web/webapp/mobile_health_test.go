package webapp

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"notes-bot/internal/health"
)

type appleRecorder struct {
	samples []health.Sample
	err     error
}

func (s *appleRecorder) SaveApple(_ context.Context, samples []health.Sample, _ []string) error {
	s.samples = samples
	return s.err
}

func TestHealthWriteOnlyMobile(t *testing.T) {
	a := testApp(t)
	h := a.NewMobileRouter()
	const path = "/mobile/v1/health/apple"
	const body = `{"samples":[{"id":"d5bcfe4e-7264-4d55-ae66-5fb6eedc11a1","metric":"heart_rate","start":"2026-01-02T03:04:05.001Z","end":"2026-01-02T03:04:05.001Z","value":70,"origin":"synthetic"}],"deleted":[]}`
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	post := func(body string) int { return mobileRequest(h, http.MethodPost, path, token, body).Code }
	require.Equal(t, 401, mobileRequest(h, "POST", path, "", body).Code)
	require.Equal(t, 405, mobileRequest(h, "GET", path, token, "").Code)
	require.Equal(t, 503, post(body))
	s := &appleRecorder{}
	a.Health = s
	for _, bad := range []string{
		strings.Replace(body, `"value":70,`, "", 1), strings.Replace(body, "70,", "null,", 1),
		strings.Replace(body, `"id":`, `"source":"huawei","id":`, 1),
		body + "{}", strings.Repeat(" ", 256<<10) + body,
	} {
		require.Equal(t, 400, post(bad))
	}
	require.Nil(t, s.samples)
	require.Equal(t, 200, post(body))
	require.Len(t, s.samples, 1)
	require.Equal(t, 70.0, s.samples[0].Value)
	require.Equal(t, "heart_rate", s.samples[0].Metric)
	s.err = health.ErrInvalid
	require.Equal(t, 400, post(body))
	s.err = errors.New("private data")
	response := mobileRequest(h, "POST", path, token, body)
	require.Equal(t, 503, response.Code)
	require.JSONEq(t, `{"error":503}`, response.Body.String())
	require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
}

// This test uses only the disposable loopback database from make test-health-db.
func TestHealthPostgres(t *testing.T) {
	if os.Getenv("NOTES_HEALTH_TEST") != "1" {
		t.Skip("run make test-health-db")
	}
	ctx := t.Context()
	const dsn = "host=127.0.0.1 port=55442 dbname=notes_health sslmode=disable connect_timeout=3"
	apple, err := health.Open(ctx, dsn, "apple", "synthetic-apple")
	require.NoError(t, err)
	defer apple.Close()
	huawei, err := health.Open(ctx, dsn, "huawei", "synthetic-huawei")
	require.NoError(t, err)
	defer huawei.Close()
	grafana, err := pgx.Connect(ctx, dsn+" user=health_grafana password=synthetic-grafana")
	require.NoError(t, err)
	defer grafana.Close(ctx)
	a := testApp(t)
	a.Health = apple
	h := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	post := func(samples []health.Sample, deleted ...string) {
		b, err := json.Marshal(map[string]any{"samples": samples, "deleted": deleted})
		require.NoError(t, err)
		res := mobileRequest(h, "POST", "/mobile/v1/health/apple", token, string(b))
		require.Equal(t, 200, res.Code)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	id := uuid.NewString()
	sample := health.Sample{ID: id, Start: now, End: now, Origin: "fixture." + id, Value: 10, Metric: "steps"}
	assertTotal := func(source string, count int, total float64) {
		var n int
		var v float64
		err := grafana.QueryRow(ctx, "SELECT count(*), coalesce(sum(value),0) FROM public.health_metrics WHERE origin=$1 AND source=$2", sample.Origin, source).Scan(&n, &v)
		require.NoError(t, err)
		require.Equal(t, count, n)
		require.Equal(t, total, v)
	}
	post([]health.Sample{sample})
	post([]health.Sample{sample})
	assertTotal("apple", 1, 10)
	sample.Value = 12
	post([]health.Sample{sample})
	assertTotal("apple", 1, 12)
	require.NoError(t, huawei.SaveHuawei(ctx, []health.Sample{sample}))
	assertTotal("huawei", 1, 12)
	// A valid but wrong-source write is rejected by PostgreSQL RLS.
	require.Error(t, apple.SaveHuawei(ctx, []health.Sample{sample}))
	require.Error(t, huawei.DeleteHuawei(ctx, []string{"invalid id"}))
	_, err = grafana.Exec(ctx, "SELECT * FROM public.measurements")
	require.Error(t, err)
	_, err = grafana.Exec(ctx, "DELETE FROM public.health_metrics WHERE false")
	require.Error(t, err)
	workout := sample
	workout.ID = uuid.NewString()
	workout.Metric = "workout"
	energy := workout
	energy.ID += ".energy"
	energy.Metric = "workout_energy"
	post([]health.Sample{workout, energy})
	assertTotal("apple", 3, 36)
	post(nil, id, id, workout.ID)
	post([]health.Sample{sample, energy})
	assertTotal("apple", 0, 0)
	assertTotal("huawei", 1, 12)
	require.NoError(t, huawei.DeleteHuawei(ctx, []string{id}))
	require.NoError(t, huawei.SaveHuawei(ctx, []health.Sample{sample}))
	assertTotal("huawei", 0, 0)
}
