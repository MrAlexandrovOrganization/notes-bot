package webapp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"

	pb "notes-bot/proto/georeminders/v1"
	loc "notes-bot/proto/location/v1"
)

type webZoneBlacklistClient struct {
	webGeoRemindersClient
	rules      []*loc.ZoneBlacklistRule
	saves      []*pb.SaveZoneBlacklistRuleRequest
	exceptions []*pb.AddZoneBlacklistExceptionRequest
}

func (c *webZoneBlacklistClient) ListZoneBlacklist(_ context.Context, req *pb.ListZoneBlacklistRequest, _ ...grpc.CallOption) (*loc.ListZoneBlacklistResponse, error) {
	c.listOwner = req.GetUserId()
	return &loc.ListZoneBlacklistResponse{Rules: c.rules}, nil
}

func (c *webZoneBlacklistClient) SaveZoneBlacklistRule(_ context.Context, req *pb.SaveZoneBlacklistRuleRequest, _ ...grpc.CallOption) (*loc.SaveZoneBlacklistRuleResponse, error) {
	c.saves = append(c.saves, req)
	return &loc.SaveZoneBlacklistRuleResponse{Rule: proto.CloneOf(req.GetChange().GetRule())}, nil
}

func (c *webZoneBlacklistClient) AddZoneBlacklistException(_ context.Context, req *pb.AddZoneBlacklistExceptionRequest, _ ...grpc.CallOption) (*loc.AddZoneBlacklistExceptionResponse, error) {
	c.exceptions = append(c.exceptions, req)
	return &loc.AddZoneBlacklistExceptionResponse{}, nil
}

func TestWebZoneBlacklistThroughLocations(t *testing.T) {
	a := testApp(t)
	a.Cfg.RootID = 101
	a.Cfg.TimezoneOffsetHours = 3
	a.Workflows = &webWorkflowClient{}
	geo := &webZoneBlacklistClient{
		webGeoRemindersClient: webGeoRemindersClient{
			places: []*loc.Place{{Id: uuid.NewString(), Name: "Условный дом", RadiusM: 500}},
		},
		rules: []*loc.ZoneBlacklistRule{{Id: 7, Name: "Условный город", Latitude: 5, Longitude: 6, RadiusM: 25000, Mode: "outside", Enabled: true}},
	}
	a.GeoReminders = geo
	handler := a.NewRouter()
	token := a.signSession(automationSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	request := func(method, path, cookie, origin, agent string, fields url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "https://notes.invalid"+path, strings.NewReader(fields.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		r.Header.Set("User-Agent", agent)
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: automationCookieName, Value: cookie})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}

	const locationsPath = "/automations/places"
	const newNotes = "NotesLocationsSettings/1"
	newHome := request(http.MethodGet, "/automations", token, "", newNotes, nil)
	require.Equal(t, http.StatusOK, newHome.Code)
	require.NotContains(t, newHome.Body.String(), "href=\""+locationsPath+"\"")
	oldHome := request(http.MethodGet, "/automations", token, "", "Notes", nil)
	require.Contains(t, oldHome.Body.String(), "href=\""+locationsPath+"\"")
	locations := request(http.MethodGet, locationsPath, token, "", newNotes, nil)
	require.Equal(t, http.StatusOK, locations.Code)
	require.Contains(t, locations.Body.String(), "Условный дом")
	require.Contains(t, locations.Body.String(), "href=\""+zoneBlacklistPath+"\"")
	require.Contains(t, locations.Body.String(), "data-max-radius=\"10000\"")
	require.NotContains(t, locations.Body.String(), "href=\"/automations\"")

	require.Equal(t, http.StatusSeeOther, request(http.MethodGet, zoneBlacklistPath, "", "", "", nil).Code)
	zones := request(http.MethodGet, zoneBlacklistPath, token, "", newNotes, nil)
	require.Equal(t, http.StatusOK, zones.Code)
	require.Contains(t, zones.Body.String(), "Условный город")
	require.Contains(t, zones.Body.String(), "data-max-radius=\"100000\"")
	require.Equal(t, a.Cfg.RootID, geo.listOwner)

	form := url.Values{
		"request_id": {uuid.NewString()}, "name": {" Новая зона "}, "latitude": {"0"}, "longitude": {"6,25"},
		"radius": {"40000"}, "mode": {"outside"}, "enabled": {"yes"},
	}
	require.Equal(t, http.StatusForbidden, request(http.MethodPost, zoneBlacklistPath, token, "https://other.invalid", newNotes, form).Code)
	form.Set("radius", "100001")
	require.Equal(t, http.StatusBadRequest, request(http.MethodPost, zoneBlacklistPath, token, "https://notes.invalid", newNotes, form).Code)
	require.Empty(t, geo.saves)
	form.Set("radius", "40000")
	saved := request(http.MethodPost, zoneBlacklistPath, token, "https://notes.invalid", newNotes, form)
	require.Equal(t, http.StatusSeeOther, saved.Code)
	require.Equal(t, zoneBlacklistPath+"?saved=1", saved.Header().Get("Location"))
	savedRule := geo.saves[0]
	require.Equal(t, a.Cfg.RootID, savedRule.GetUserId())
	require.Equal(t, form.Get("request_id"), savedRule.GetChange().GetRequestId())
	require.Equal(t, "outside", savedRule.GetChange().GetRule().GetMode())
	require.Equal(t, float64(40000), savedRule.GetChange().GetRule().GetRadiusM())
	require.Equal(t, 6.25, savedRule.GetChange().GetRule().GetLongitude())

	edit := request(http.MethodGet, zoneBlacklistPath+"/7", token, "", newNotes, nil)
	require.Equal(t, http.StatusOK, edit.Code)
	require.Contains(t, edit.Body.String(), "Редактировать зону")
	require.Contains(t, edit.Body.String(), "UTC+03:00")
	form.Set("id", "7")
	form.Set("mode", "inside")
	form.Del("enabled")
	require.Equal(t, http.StatusSeeOther, request(http.MethodPost, zoneBlacklistPath, token, "https://notes.invalid", newNotes, form).Code)
	require.EqualValues(t, 7, geo.saves[1].GetChange().GetRule().GetId())
	require.Equal(t, "inside", geo.saves[1].GetChange().GetRule().GetMode())
	require.False(t, geo.saves[1].GetChange().GetRule().GetEnabled())

	exception := url.Values{
		"id": {"7"}, "request_id": {uuid.NewString()}, "starts_at": {"2026-12-10T09:00"}, "ends_at": {"2026-12-10T08:00"},
	}
	require.Equal(t, http.StatusBadRequest, request(http.MethodPost, zoneBlacklistPath+"/exceptions", token, "https://notes.invalid", newNotes, exception).Code)
	require.Empty(t, geo.exceptions)
	exception.Set("ends_at", "2026-12-10T12:00")
	confirmed := request(http.MethodPost, zoneBlacklistPath+"/exceptions", token, "https://notes.invalid", newNotes, exception)
	require.Equal(t, http.StatusSeeOther, confirmed.Code)
	require.Equal(t, zoneBlacklistPath+"/7?exception=1", confirmed.Header().Get("Location"))
	require.Equal(t, a.Cfg.RootID, geo.exceptions[0].GetUserId())
	require.Equal(t, "2026-12-10T06:00:00Z", geo.exceptions[0].GetException().GetStartsAt().AsTime().Format(time.RFC3339))
}
