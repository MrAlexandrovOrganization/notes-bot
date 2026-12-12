package webapp

import (
	"net/http"
	"time"

	pb "notes-bot/proto/georeminders/v1"
)

type mobileGeoRule struct {
	ID         int64   `json:"id"`
	Title      string  `json:"title"`
	PlaceName  string  `json:"place_name"`
	Latitude   float64 `json:"latitude"`
	Longitude  float64 `json:"longitude"`
	RadiusM    float64 `json:"radius_m"`
	Transition string  `json:"transition"`
	Repeat     string  `json:"repeat"`
}

type mobileGeoEvent struct {
	ID         int64     `json:"id"`
	Title      string    `json:"title"`
	PlaceName  string    `json:"place_name"`
	Transition string    `json:"transition"`
	FiredAt    time.Time `json:"fired_at"`
	ExpiresAt  time.Time `json:"expires_at"`
}

func (a *App) mobileGeoRules(w http.ResponseWriter, r *http.Request) {
	if a.GeoReminders == nil {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	out, err := a.GeoReminders.ListMobileRules(r.Context(), &pb.ListMobileRulesRequest{UserId: a.Cfg.RootID})
	if err != nil {
		mobileFailure(w, err)
		return
	}
	rules := make([]mobileGeoRule, 0, len(out.GetRules()))
	for _, rule := range out.GetRules() {
		rules = append(rules, mobileGeoRule{
			ID: rule.GetId(), Title: rule.GetTitle(), PlaceName: rule.GetPlaceName(),
			Latitude: rule.GetLatitude(), Longitude: rule.GetLongitude(), RadiusM: rule.GetRadiusM(),
			Transition: rule.GetTransition(), Repeat: rule.GetRepeat(),
		})
	}
	mobileJSON(w, http.StatusOK, struct {
		Rules []mobileGeoRule `json:"rules"`
	}{Rules: rules})
}

func (a *App) mobileGeoEvents(w http.ResponseWriter, r *http.Request) {
	if a.GeoReminders == nil {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	out, err := a.GeoReminders.ListMobileEvents(r.Context(), &pb.ListMobileEventsRequest{UserId: a.Cfg.RootID})
	if err != nil {
		mobileFailure(w, err)
		return
	}
	events := make([]mobileGeoEvent, 0, len(out.GetEvents()))
	for _, event := range out.GetEvents() {
		events = append(events, mobileGeoEvent{
			ID: event.GetId(), Title: event.GetTitle(), PlaceName: event.GetPlaceName(), Transition: event.GetTransition(),
			FiredAt: event.GetFiredAt().AsTime(), ExpiresAt: event.GetExpiresAt().AsTime(),
		})
	}
	mobileJSON(w, http.StatusOK, struct {
		Events []mobileGeoEvent `json:"events"`
	}{Events: events})
}
