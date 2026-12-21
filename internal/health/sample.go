// Package health stores personal measurements for the single owner of Notes.
// A writer never selects its source from the incoming JSON.
package health

import (
	"errors"
	"math"
	"regexp"
	"strings"
	"time"
)

type Sample struct {
	ID     string    `json:"id"`
	Metric string    `json:"metric"`
	Start  time.Time `json:"start"`
	End    time.Time `json:"end"`
	Value  float64   `json:"value"`
	Origin string    `json:"origin"`
	Kind   string    `json:"kind,omitempty"`
}

var ErrInvalid = errors.New("invalid health batch")

var (
	appleID    = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)
	code       = regexp.MustCompile(`^[A-Za-z0-9_.-]{0,64}$`)
	bundle     = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,255}$`)
	identifier = regexp.MustCompile(`^[!-~]{1,255}$`)
)

// Unit is part of the ingestion contract. Clients convert before uploading.
var units = map[string]string{
	"sleep_score": "score", "sleep_awakenings": "count", "sleep_duration": "s", "muscle_mass": "kg",
	"steps": "count", "distance": "m", "flights": "count",
	"active_energy": "kcal", "basal_energy": "kcal",
	"heart_rate": "bpm", "resting_heart_rate": "bpm", "walking_heart_rate": "bpm",
	"hrv": "ms", "spo2": "%", "respiratory_rate": "/min", "vo2_max": "ml/kg/min",
	"weight": "kg", "height": "cm", "bmi": "kg/m2", "body_fat": "%", "lean_body_mass": "kg",
	"body_temperature": "degC", "wrist_temperature": "degC",
	"blood_pressure_systolic": "mmHg", "blood_pressure_diastolic": "mmHg",
	"stress": "score", "sleep": "s", "workout": "s", "workout_distance": "m", "workout_energy": "kcal",
	"mindfulness": "s", "stand": "min", "exercise": "min", "glucose": "mmol/L",
	"walking_speed": "m/s", "running_speed": "m/s", "step_length": "m",
	"walking_asymmetry": "%", "double_support": "%", "daylight": "s",
}

func valid(s Sample, now time.Time) bool {
	return units[s.Metric] != "" && code.MatchString(s.Kind) &&
		identifier.MatchString(s.ID) && identifier.MatchString(s.Origin) &&
		!math.IsNaN(s.Value) && math.Abs(s.Value) <= 1e12 &&
		s.Start.Unix() >= 0 && !s.End.Before(s.Start) && !s.End.After(now.Add(24*time.Hour))
}

func normalizeApple(samples []Sample, deleted []string, now time.Time) error {
	if n := len(samples) + len(deleted); n == 0 || n > 250 {
		return ErrInvalid
	}
	for i := range samples {
		s := &samples[i]
		s.ID = strings.ToLower(s.ID)
		suffix := ""
		switch s.Metric {
		case "workout_distance":
			suffix = ".distance"
		case "workout_energy":
			suffix = ".energy"
		}
		parent, ok := strings.CutSuffix(s.ID, suffix)
		if !ok || !appleID.MatchString(parent) || !bundle.MatchString(s.Origin) || !valid(*s, now) {
			return ErrInvalid
		}
	}
	for i, id := range deleted {
		deleted[i] = strings.ToLower(id)
		if !appleID.MatchString(deleted[i]) {
			return ErrInvalid
		}
	}
	return nil
}
