package health

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestHealthValidation(t *testing.T) {
	now := time.Now()
	const id = "76ff8d8e-093e-45c4-8610-939b7b325ae2"
	validSample := Sample{ID: strings.ToUpper(id), Origin: "com.example.test", Metric: "steps", Start: now, End: now}
	batch := []Sample{validSample}
	require.NoError(t, normalizeApple(batch, nil, now))
	require.Equal(t, id, batch[0].ID)
	for _, breakSample := range []func(*Sample){
		func(v *Sample) { v.Origin = "token?private=1" },
		func(v *Sample) { v.ID = "other" },
		func(v *Sample) { v.Metric = "unknown" },
		func(v *Sample) { v.Kind = strings.Repeat("x", 65) },
		func(v *Sample) { v.End = now.Add(-time.Hour) },
		func(v *Sample) { v.Start = time.Time{} },
		func(v *Sample) { v.End = now.Add(25 * time.Hour) },
		func(v *Sample) { v.Value = math.NaN() },
		func(v *Sample) { v.Value = math.Inf(1) },
		func(v *Sample) { v.Metric = "workout_energy" },
	} {
		v := validSample
		breakSample(&v)
		require.ErrorIs(t, normalizeApple([]Sample{v}, nil, now), ErrInvalid)
	}
	require.ErrorIs(t, normalizeApple(nil, nil, now), ErrInvalid)
	require.ErrorIs(t, normalizeApple(batch, make([]string, 250), now), ErrInvalid)
	require.ErrorIs(t, normalizeApple(batch, []string{"bad"}, now), ErrInvalid)
	require.NoError(t, normalizeApple(nil, []string{id}, now))
}
