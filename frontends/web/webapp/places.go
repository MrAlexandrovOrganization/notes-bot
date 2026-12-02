package webapp

import (
	"context"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"notes-bot/frontends/web/views"
	pb "notes-bot/proto/georeminders/v1"
	loc "notes-bot/proto/location/v1"
)

const (
	placesTimeout  = 8 * time.Second
	minPlaceRadius = 100
	maxPlaceRadius = 10000
)

func (a *App) listPlaces(ctx context.Context) ([]*loc.Place, error) {
	if a.GeoReminders == nil {
		return nil, status.Error(codes.Unavailable, "location service unavailable")
	}
	out, err := a.GeoReminders.ListPlaces(ctx, &pb.ListPlacesRequest{UserId: a.Cfg.RootID})
	return out.GetPlaces(), err
}

func (a *App) handlePlaces(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), placesTimeout)
	defer cancel()
	id := r.PathValue("id")
	placeList, err := a.listPlaces(ctx)
	d := views.PlacesData{
		Places: placeList,
		Form:   views.PlaceForm{ID: id, RequestID: uuid.NewString(), Radius: strconv.Itoa(minPlaceRadius)},
		Saved:  r.URL.Query().Get("saved") == "1",
	}
	if err != nil {
		http.Error(w, views.PlacesUnavailable, http.StatusServiceUnavailable)
		return
	}
	if id != "" {
		place := findPlace(placeList, id)
		if place == nil {
			http.Error(w, views.PlaceMissing, http.StatusNotFound)
			return
		}
		d.Form.Name = place.Name
		d.Form.Latitude = formatPlaceNumber(place.Latitude)
		d.Form.Longitude = formatPlaceNumber(place.Longitude)
		d.Form.Radius = formatPlaceNumber(place.RadiusM)
	}
	a.render(w, r, views.Places(d))
}

func findPlace(places []*loc.Place, id string) *loc.Place {
	for _, place := range places {
		if place.GetId() == id {
			return place
		}
	}
	return nil
}

func formatPlaceNumber(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}

func parsePlaceNumber(input string, min, max float64) (float64, bool) {
	value, err := strconv.ParseFloat(strings.Replace(strings.TrimSpace(input), ",", ".", 1), 64)
	return value, err == nil && !math.IsNaN(value) && value >= min && value <= max
}

func parsePlaceForm(form views.PlaceForm) (*loc.Place, bool) {
	name := strings.TrimSpace(form.Name)
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > 80 || name == "" || strings.ContainsAny(name, "\r\n") {
		return nil, false
	}
	latitude, validLatitude := parsePlaceNumber(form.Latitude, -90, 90)
	longitude, validLongitude := parsePlaceNumber(form.Longitude, -180, 180)
	radius, validRadius := parsePlaceNumber(form.Radius, minPlaceRadius, maxPlaceRadius)
	if !validLatitude || !validLongitude || !validRadius {
		return nil, false
	}
	return &loc.Place{
		Id:                  form.ID,
		Name:                name,
		Latitude:            latitude,
		Longitude:           longitude,
		RadiusM:             radius,
		ConfirmationSeconds: 60,
	}, true
}

func (a *App) handleSavePlace(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, views.PlaceInvalid, http.StatusBadRequest)
		return
	}
	form := views.PlaceForm{
		ID:        r.PostFormValue("id"),
		RequestID: r.PostFormValue("request_id"),
		Name:      r.PostFormValue("name"),
		Latitude:  r.PostFormValue("latitude"),
		Longitude: r.PostFormValue("longitude"),
		Radius:    r.PostFormValue("radius"),
	}

	ctx, cancel := context.WithTimeout(r.Context(), placesTimeout)
	defer cancel()
	places, err := a.listPlaces(ctx)
	d := views.PlacesData{Places: places, Form: form}
	if err != nil {
		a.renderPlaceError(w, r, d, http.StatusServiceUnavailable, views.PlacesUnavailable)
		return
	}
	place, valid := parsePlaceForm(form)
	if _, err := uuid.Parse(form.RequestID); err != nil {
		d.Form.RequestID = uuid.NewString()
		valid = false
	}
	if !valid {
		a.renderPlaceError(w, r, d, http.StatusBadRequest, views.PlaceInvalid)
		return
	}
	if form.ID != "" {
		previous := findPlace(places, form.ID)
		if previous == nil {
			a.renderPlaceError(w, r, d, http.StatusNotFound, views.PlaceMissing)
			return
		}
		place.ConfirmationSeconds = previous.ConfirmationSeconds
	}
	if _, err := a.GeoReminders.SavePlace(ctx, &pb.SavePlaceRequest{UserId: a.Cfg.RootID, RequestId: form.RequestID, Place: place}); err != nil {
		code, message := placeMutationError(err)
		a.renderPlaceError(w, r, d, code, message)
		return
	}
	http.Redirect(w, r, "/automations/places?saved=1", http.StatusSeeOther)
}

func placeMutationError(err error) (int, string) {
	switch status.Code(err) {
	case codes.InvalidArgument:
		return http.StatusBadRequest, views.PlaceInvalid
	case codes.NotFound:
		return http.StatusNotFound, views.PlaceMissing
	case codes.AlreadyExists:
		return http.StatusConflict, views.PlaceConflict
	case codes.ResourceExhausted:
		return http.StatusConflict, views.PlaceLimit
	default:
		return http.StatusServiceUnavailable, views.PlacesUnavailable
	}
}

func (a *App) renderPlaceError(w http.ResponseWriter, r *http.Request, d views.PlacesData, code int, message string) {
	d.Error = message
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	a.render(w, r, views.Places(d))
}
