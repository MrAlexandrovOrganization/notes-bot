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

type webGeoRemindersClient struct {
	pb.GeoRemindersServiceClient
	places    []*loc.Place
	listOwner int64
	saves     []*pb.SavePlaceRequest
}

func (c *webGeoRemindersClient) ListPlaces(_ context.Context, req *pb.ListPlacesRequest, _ ...grpc.CallOption) (*pb.ListPlacesResponse, error) {
	c.listOwner = req.GetUserId()
	return &pb.ListPlacesResponse{Places: c.places}, nil
}

func (c *webGeoRemindersClient) SavePlace(_ context.Context, req *pb.SavePlaceRequest, _ ...grpc.CallOption) (*pb.SavePlaceResponse, error) {
	c.saves = append(c.saves, req)
	place := proto.CloneOf(req.GetPlace())
	if place.Id == "" {
		place.Id = req.GetRequestId()
	}
	for i, existing := range c.places {
		if existing.GetId() == place.Id {
			c.places[i] = place
			return &pb.SavePlaceResponse{Place: place}, nil
		}
	}
	c.places = append(c.places, place)
	return &pb.SavePlaceResponse{Place: place}, nil
}

func TestWebPlacesUseSharedLocationAndScopedSession(t *testing.T) {
	const path = "/automations/places"
	a := testApp(t)
	a.Cfg.RootID = 101
	existingID := uuid.NewString()
	geo := &webGeoRemindersClient{places: []*loc.Place{
		{Id: existingID, Name: "Из Telegram", Latitude: 12.25, Longitude: -33.75, RadiusM: 250.5, ConfirmationSeconds: 120},
	}}
	a.GeoReminders = geo
	handler := a.NewRouter()
	token := a.signSession(automationSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	request := func(method, path, cookie, origin string, fields url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "https://notes.invalid"+path, strings.NewReader(fields.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: automationCookieName, Value: cookie})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	require.Equal(t, http.StatusSeeOther, request(http.MethodGet, path, "", "", nil).Code)
	page := request(http.MethodGet, path, token, "", nil)
	require.Equal(t, http.StatusOK, page.Code)
	require.Contains(t, page.Body.String(), "Из Telegram")
	require.Contains(t, page.Body.String(), `class="notes-app notes-embedded"`)
	require.Equal(t, a.Cfg.RootID, geo.listOwner)
	edit := request(http.MethodGet, path+"/"+existingID, token, "", nil)
	require.Equal(t, http.StatusOK, edit.Code)
	require.Contains(t, edit.Body.String(), `value="250.5"`)

	newID := uuid.NewString()
	form := url.Values{
		"request_id": {newID},
		"name":       {"  Прогулка  "},
		"latitude":   {"0"},
		"longitude":  {"12,25"},
		"radius":     {"180.5"},
	}
	require.Equal(t, http.StatusForbidden, request(http.MethodPost, path, token, "https://other.invalid", form).Code)
	require.Empty(t, geo.saves)
	for _, invalid := range []string{"", "NaN", "Inf", "90.01"} {
		form.Set("latitude", invalid)
		require.Equal(t, http.StatusBadRequest, request(http.MethodPost, path, token, "https://notes.invalid", form).Code)
	}
	require.Empty(t, geo.saves)
	form.Set("latitude", "0")
	for range 2 {
		saved := request(http.MethodPost, path, token, "https://notes.invalid", form)
		require.Equal(t, http.StatusSeeOther, saved.Code)
		require.Equal(t, path+"?saved=1", saved.Header().Get("Location"))
	}
	require.Len(t, geo.places, 2)
	created := geo.saves[0]
	require.Equal(t, a.Cfg.RootID, created.GetUserId())
	require.Equal(t, newID, created.GetRequestId())
	require.Equal(t, newID, geo.saves[1].GetRequestId())
	require.Empty(t, created.GetPlace().GetId())
	require.Equal(t, "Прогулка", created.GetPlace().GetName())
	require.Zero(t, created.GetPlace().GetLatitude())
	require.Equal(t, 12.25, created.GetPlace().GetLongitude())
	require.Equal(t, 180.5, created.GetPlace().GetRadiusM())
	require.EqualValues(t, 60, created.GetPlace().GetConfirmationSeconds())
	require.Contains(t, request(http.MethodGet, path, token, "", nil).Body.String(), "Прогулка")

	form.Set("id", existingID)
	saved := request(http.MethodPost, path, token, "https://notes.invalid", form)
	require.Equal(t, http.StatusSeeOther, saved.Code)
	updated := geo.saves[2].GetPlace()
	require.Equal(t, existingID, updated.GetId())
	require.EqualValues(t, 120, updated.GetConfirmationSeconds())
}
