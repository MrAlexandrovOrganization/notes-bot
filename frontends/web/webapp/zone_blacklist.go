package webapp

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"notes-bot/frontends/web/views"
	pb "notes-bot/proto/georeminders/v1"
	loc "notes-bot/proto/location/v1"
)

const zoneBlacklistPath = "/automations/places/blacklist"

func (a *App) zoneBlacklistData(ctx context.Context, id string) (views.ZoneBlacklistData, error) {
	timezone := time.FixedZone("", a.Cfg.TimezoneOffsetHours*3600)
	data := views.ZoneBlacklistData{
		Form: views.ZoneBlacklistForm{
			PlaceForm: views.PlaceForm{RequestID: uuid.NewString(), Radius: "100"},
			Mode:      "inside", Enabled: true,
		},
		Exception: views.ZoneBlacklistExceptionForm{RequestID: uuid.NewString()},
		Timezone:  "UTC" + time.Now().In(timezone).Format("-07:00"),
	}
	if a.GeoReminders == nil {
		return data, status.Error(codes.Unavailable, "location service unavailable")
	}
	out, err := a.GeoReminders.ListZoneBlacklist(ctx, &pb.ListZoneBlacklistRequest{UserId: a.Cfg.RootID})
	if err != nil {
		return data, err
	}
	data.Rules = out.GetRules()
	if id == "" {
		return data, nil
	}
	for _, rule := range data.Rules {
		if strconv.FormatInt(rule.GetId(), 10) == id {
			data.Form = views.ZoneBlacklistForm{
				PlaceForm: views.PlaceForm{
					ID: id, RequestID: data.Form.RequestID, Name: rule.GetName(),
					Latitude: formatPlaceNumber(rule.GetLatitude()), Longitude: formatPlaceNumber(rule.GetLongitude()),
					Radius: formatPlaceNumber(rule.GetRadiusM()),
				},
				Mode: rule.GetMode(), Enabled: rule.GetEnabled(),
			}
			return data, nil
		}
	}
	return data, status.Error(codes.NotFound, "zone rule not found")
}

func (a *App) handleZoneBlacklist(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), placesTimeout)
	defer cancel()
	data, err := a.zoneBlacklistData(ctx, r.PathValue("id"))
	if err != nil {
		a.renderZoneBlacklistError(w, r, data, err, views.ZoneBlacklistInvalid)
		return
	}
	data.Saved = r.URL.Query().Get("saved") == "1"
	data.ExceptionSaved = r.URL.Query().Get("exception") == "1"
	a.render(w, r, views.ZoneBlacklist(data))
}

func parseZoneBlacklistRule(form views.ZoneBlacklistForm) (*loc.ZoneBlacklistRule, error) {
	invalid := status.Error(codes.InvalidArgument, "invalid zone rule")
	var id int64
	if form.ID != "" {
		var err error
		id, err = strconv.ParseInt(form.ID, 10, 64)
		if err != nil || id <= 0 {
			return nil, invalid
		}
	}
	name := strings.TrimSpace(form.Name)
	if !utf8.ValidString(name) || name == "" || utf8.RuneCountInString(name) > 80 || strings.ContainsAny(name, "\x00\r\n") {
		return nil, invalid
	}
	lat, validLat := parsePlaceNumber(form.Latitude, -90, 90)
	lon, validLon := parsePlaceNumber(form.Longitude, -180, 180)
	radius, validRadius := parsePlaceNumber(form.Radius, 0, 100000)
	if !validLat || !validLon || !validRadius || radius == 0 || (form.Mode != "inside" && form.Mode != "outside") {
		return nil, invalid
	}
	return &loc.ZoneBlacklistRule{Id: id, Name: name, Latitude: lat, Longitude: lon, RadiusM: radius, Mode: form.Mode, Enabled: form.Enabled}, nil
}

func (a *App) handleSaveZoneBlacklistRule(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if r.ParseForm() != nil {
		http.Error(w, views.ZoneBlacklistInvalid, http.StatusBadRequest)
		return
	}
	form := views.ZoneBlacklistForm{
		PlaceForm: views.PlaceForm{
			ID: r.PostFormValue("id"), RequestID: r.PostFormValue("request_id"), Name: r.PostFormValue("name"),
			Latitude: r.PostFormValue("latitude"), Longitude: r.PostFormValue("longitude"), Radius: r.PostFormValue("radius"),
		},
		Mode: r.PostFormValue("mode"), Enabled: r.PostFormValue("enabled") == "yes",
	}
	ctx, cancel := context.WithTimeout(r.Context(), placesTimeout)
	defer cancel()
	rule, err := parseZoneBlacklistRule(form)
	if _, uuidErr := uuid.Parse(form.RequestID); uuidErr != nil {
		form.RequestID = uuid.NewString()
		err = status.Error(codes.InvalidArgument, "invalid request id")
	}
	if err == nil {
		if a.GeoReminders == nil {
			err = status.Error(codes.Unavailable, "location service unavailable")
		} else {
			_, err = a.GeoReminders.SaveZoneBlacklistRule(ctx, &pb.SaveZoneBlacklistRuleRequest{
				UserId: a.Cfg.RootID, Change: &loc.SaveZoneBlacklistRuleRequest{Rule: rule, RequestId: form.RequestID},
			})
		}
	}
	if err != nil {
		data, _ := a.zoneBlacklistData(ctx, form.ID)
		data.Form = form
		a.renderZoneBlacklistError(w, r, data, err, views.ZoneBlacklistInvalid)
		return
	}
	http.Redirect(w, r, zoneBlacklistPath+"?saved=1", http.StatusSeeOther)
}

func (a *App) handleAddZoneBlacklistException(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if r.ParseForm() != nil {
		http.Error(w, views.ZoneBlacklistExceptionInvalid, http.StatusBadRequest)
		return
	}
	rawID := r.PostFormValue("id")
	form := views.ZoneBlacklistExceptionForm{
		RequestID: r.PostFormValue("request_id"), StartsAt: r.PostFormValue("starts_at"), EndsAt: r.PostFormValue("ends_at"),
	}
	ctx, cancel := context.WithTimeout(r.Context(), placesTimeout)
	defer cancel()
	data, err := a.zoneBlacklistData(ctx, rawID)
	if err == nil {
		timezone := time.FixedZone("", a.Cfg.TimezoneOffsetHours*3600)
		start, startErr := time.ParseInLocation("2006-01-02T15:04", form.StartsAt, timezone)
		end, endErr := time.ParseInLocation("2006-01-02T15:04", form.EndsAt, timezone)
		ruleID, ruleErr := strconv.ParseInt(data.Form.ID, 10, 64)
		_, uuidErr := uuid.Parse(form.RequestID)
		if uuidErr != nil {
			form.RequestID = uuid.NewString()
		}
		if ruleErr != nil || ruleID <= 0 || uuidErr != nil || startErr != nil || endErr != nil || !end.After(start) {
			err = status.Error(codes.InvalidArgument, "invalid exception period")
		} else {
			_, err = a.GeoReminders.AddZoneBlacklistException(ctx, &pb.AddZoneBlacklistExceptionRequest{
				UserId: a.Cfg.RootID, Exception: &loc.AddZoneBlacklistExceptionRequest{
					RuleId: ruleID, StartsAt: timestamppb.New(start), EndsAt: timestamppb.New(end), RequestId: form.RequestID,
				},
			})
		}
	}
	if err != nil {
		data.Exception = form
		a.renderZoneBlacklistError(w, r, data, err, views.ZoneBlacklistExceptionInvalid)
		return
	}
	http.Redirect(w, r, zoneBlacklistPath+"/"+data.Form.ID+"?exception=1", http.StatusSeeOther)
}

func (a *App) renderZoneBlacklistError(w http.ResponseWriter, r *http.Request, data views.ZoneBlacklistData, err error, invalid string) {
	code, message := http.StatusServiceUnavailable, views.ZoneBlacklistUnavailable
	switch status.Code(err) {
	case codes.InvalidArgument:
		code, message = http.StatusBadRequest, invalid
	case codes.NotFound:
		code, message = http.StatusNotFound, views.ZoneBlacklistMissing
	case codes.AlreadyExists, codes.ResourceExhausted, codes.FailedPrecondition:
		code, message = http.StatusConflict, views.ZoneBlacklistConflict
	}
	data.Error = message
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	a.render(w, r, views.ZoneBlacklist(data))
}
