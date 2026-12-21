package huawei

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"time"

	"notes-bot/internal/health"
)

const (
	sleepType    = "com.huawei.health.record.sleep"
	phaseType    = "com.huawei.continuous.sleep.fragment"
	activityType = "activityRecords"
)

// Only allow documented read permissions. Fetch each type independently: lack
// of access to a newer device metric must not block other types in that scope.
var streams = map[string][]string{
	"step.read":             {"com.huawei.continuous.steps.delta"},
	"distance.read":         {"com.huawei.continuous.distance.delta"},
	"calories.read":         {"com.huawei.continuous.calories.burnt"},
	"strength.read":         {"com.huawei.continuous.exercise_intensity.v2"},
	"heartrate.read":        {"com.huawei.instantaneous.heart_rate", "com.huawei.instantaneous.resting_heart_rate", "com.huawei.heart_rate_variability"},
	"oxygensaturation.read": {"com.huawei.instantaneous.spo2"},
	"stress.read":           {"com.huawei.instantaneous.stress"},
	"pulmonary.read":        {"com.huawei.vo2max"},
	"heightweight.read":     {"com.huawei.instantaneous.body_weight", "com.huawei.instantaneous.height"},
	"bodytemperature.read":  {"com.huawei.instantaneous.body.temperature", "com.huawei.instantaneous.skin.temperature"},
	"bloodpressure.read":    {"com.huawei.instantaneous.blood_pressure"},
	"bloodglucose.read":     {"com.huawei.instantaneous.blood_glucose"},
	"sleep.read":            {sleepType},
	"activityrecord.read":   {activityType},
}

var fields = map[string]map[string]string{
	"com.huawei.continuous.steps.delta":           {"steps_delta": "steps"},
	"com.huawei.continuous.distance.delta":        {"distance_delta": "distance"},
	"com.huawei.continuous.calories.burnt":        {"calories": "active_energy"},
	"com.huawei.continuous.exercise_intensity.v2": {"exercise_type": "exercise"},
	"com.huawei.instantaneous.heart_rate":         {"bpm": "heart_rate"},
	"com.huawei.instantaneous.resting_heart_rate": {"bpm": "resting_heart_rate"},
	"com.huawei.heart_rate_variability":           {"heartRateVariabilityRMSSD": "hrv"},
	"com.huawei.instantaneous.spo2":               {"saturation": "spo2"},
	"com.huawei.instantaneous.stress":             {"score": "stress"},
	"com.huawei.vo2max":                           {"vo2max": "vo2_max"},
	"com.huawei.instantaneous.body_weight":        {"body_weight": "weight", "bmi": "bmi", "body_fat_rate": "body_fat", "muscle_mass": "muscle_mass"},
	"com.huawei.instantaneous.height":             {"height": "height"},
	"com.huawei.instantaneous.body.temperature":   {"temperature": "body_temperature"},
	"com.huawei.instantaneous.skin.temperature":   {"temperature": "wrist_temperature"},
	"com.huawei.instantaneous.blood_pressure":     {"systolic_pressure": "blood_pressure_systolic", "diastolic_pressure": "blood_pressure_diastolic"},
	"com.huawei.instantaneous.blood_glucose":      {"level": "glucose"},
	sleepType:                                     {"all_sleep_time": "sleep_duration", "wakeup_count": "sleep_awakenings", "sleep_score": "sleep_score"},
	phaseType:                                     {"sleep_state": "sleep"},
}

type field struct {
	Name    string   `json:"fieldName"`
	Integer *float64 `json:"integerValue"`
	Float   *float64 `json:"floatValue"`
	Long    *float64 `json:"longValue"`
	Double  *float64 `json:"doubleValue"`
}

func (f field) number() (float64, bool) {
	for _, n := range []*float64{f.Integer, f.Float, f.Long, f.Double} {
		if n != nil {
			return *n, true
		}
	}
	return 0, false
}

type point struct {
	Start     int64   `json:"startTime"`
	End       int64   `json:"endTime"`
	Type      string  `json:"dataTypeName"`
	Collector string  `json:"originalDataCollectorId"`
	Fields    []field `json:"value"`
}

type sampleSet struct {
	Collector string  `json:"dataCollectorId"`
	Points    []point `json:"samplePoints"`
	Cursor    string  `json:"cursor"`
}

func digest(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// Values and mutable sleep stages are deliberately absent from the sample key.
// Keep neither the serial number nor the raw health account/collector identifier.
func (p point) samples(collector string) ([]health.Sample, error) {
	if p.Start <= 0 || p.End < p.Start {
		return nil, errResponse
	}
	if p.Collector != "" {
		collector = p.Collector
	}
	origin := "collector." + digest(collector)[:12]
	id := digest(collector + ":" + p.Type + ":" + strconv.FormatInt(p.Start, 10) + ":" + strconv.FormatInt(p.End, 10))
	var result []health.Sample
	for _, f := range p.Fields {
		metric := fields[p.Type][f.Name]
		if metric == "" {
			continue
		}
		v, ok := f.number()
		if !ok {
			return nil, errResponse
		}
		s := health.Sample{
			ID: id + "." + metric, Metric: metric, Origin: origin, Start: time.Unix(0, p.Start).UTC(), End: time.Unix(0, p.End).UTC(), Value: v,
		}
		switch metric {
		case "hrv":
			s.Kind = "rmssd"
		case "height":
			s.Value *= 100
		case "exercise":
			s.Kind = strconv.FormatFloat(v, 'f', 0, 64)
			s.Value = s.End.Sub(s.Start).Minutes()
		case "sleep_duration":
			s.Value *= 60
		case "sleep":
			s.Kind = map[float64]string{1: "core", 2: "rem", 3: "deep", 4: "awake", 5: "asleep"}[v]
			if s.Kind == "" {
				continue
			}
			s.Value = s.End.Sub(s.Start).Seconds()
		}
		result = append(result, s)
	}
	return result, nil
}

type activity struct {
	ID      string `json:"id"`
	Type    int    `json:"activityType"`
	Start   int64  `json:"startTime"`
	End     int64  `json:"endTime"`
	Active  int64  `json:"activeTime"`
	Summary struct {
		Points []point `json:"dataSummary"`
	} `json:"activitySummary"`
}

func (a activity) samples() ([]health.Sample, error) {
	if a.End == 0 {
		return nil, nil
	} // In progress.
	if a.Start <= 0 || a.End <= a.Start || a.ID == "" {
		return nil, errResponse
	}
	duration := a.End - a.Start
	if a.Active > 0 && a.Active <= duration {
		duration = a.Active
	}
	base := health.Sample{
		ID: digest(a.ID) + ".workout", Metric: "workout", Origin: "activities", Kind: strconv.Itoa(a.Type),
		Start: time.UnixMilli(a.Start).UTC(), End: time.UnixMilli(a.End).UTC(), Value: float64(duration) / 1000,
	}
	result := []health.Sample{base}
	for _, p := range a.Summary.Points {
		for _, f := range p.Fields {
			s := base
			switch {
			case p.Type == "com.huawei.continuous.distance.total" && f.Name == "distance":
				s.Metric = "workout_distance"
			case p.Type == "com.huawei.continuous.calories.burnt.total" && f.Name == "calories_total":
				s.Metric = "workout_energy"
			default:
				continue
			}
			value, ok := f.number()
			if !ok {
				return nil, errResponse
			}
			s.Value = value
			s.ID = digest(a.ID) + "." + s.Metric
			result = append(result, s)
		}
	}
	return result, nil
}
