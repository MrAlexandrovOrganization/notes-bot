package tghandlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/color"
	"image/png"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/mymmrac/telego"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"notes-bot/frontends/telegram/config"
	"notes-bot/frontends/telegram/resources"
	"notes-bot/frontends/telegram/tgstates"
	pb "notes-bot/proto/georeminders/v1"
	loc "notes-bot/proto/location/v1"
)

type homeReviewTestClient struct {
	pb.GeoRemindersServiceClient
	episode   *loc.HomeReviewEpisode
	list      *pb.ListHomeReviewEpisodesRequest
	changes   []*pb.UpdateHomeReviewEpisodeRequest
	claimed   *pb.ClaimHomeReviewNotificationRequest
	completed *pb.CompleteHomeReviewNotificationRequest
	gets      int
}

func (c *homeReviewTestClient) ListHomeReviewEpisodes(_ context.Context, req *pb.ListHomeReviewEpisodesRequest, _ ...grpc.CallOption) (*loc.ListHomeReviewEpisodesResponse, error) {
	c.list = req
	return &loc.ListHomeReviewEpisodesResponse{Episodes: []*loc.HomeReviewEpisode{c.episode}, NextBeforeId: 42}, nil
}

func (c *homeReviewTestClient) GetHomeReviewEpisode(_ context.Context, _ *pb.GetHomeReviewEpisodeRequest, _ ...grpc.CallOption) (*loc.GetHomeReviewEpisodeResponse, error) {
	c.gets++
	return &loc.GetHomeReviewEpisodeResponse{Episode: proto.CloneOf(c.episode)}, nil
}

func (c *homeReviewTestClient) UpdateHomeReviewEpisode(_ context.Context, req *pb.UpdateHomeReviewEpisodeRequest, _ ...grpc.CallOption) (*loc.UpdateHomeReviewEpisodeResponse, error) {
	change := req.GetRequest()
	if change.GetExpectedRevision() != c.episode.GetRevision() {
		return nil, status.Error(codes.Aborted, "revision changed")
	}
	c.changes = append(c.changes, req)
	c.episode.Decision = change.GetDecision()
	c.episode.ExitAt = change.GetExitAt()
	if c.episode.GetDecision() == "away" && c.episode.ExitAt == nil {
		c.episode.ExitAt = c.episode.StartedAt
	}
	c.episode.Revision++
	return &loc.UpdateHomeReviewEpisodeResponse{Episode: proto.CloneOf(c.episode)}, nil
}

func (c *homeReviewTestClient) ClaimHomeReviewNotification(_ context.Context, req *pb.ClaimHomeReviewNotificationRequest, _ ...grpc.CallOption) (*loc.ClaimHomeReviewNotificationResponse, error) {
	c.claimed = req
	return &loc.ClaimHomeReviewNotificationResponse{Episode: proto.CloneOf(c.episode), LeaseToken: "test-lease"}, nil
}

func (c *homeReviewTestClient) CompleteHomeReviewNotification(_ context.Context, req *pb.CompleteHomeReviewNotificationRequest, _ ...grpc.CallOption) (*loc.CompleteHomeReviewNotificationResponse, error) {
	c.completed = req
	return &loc.CompleteHomeReviewNotificationResponse{}, nil
}

type homeReviewTestRequest struct {
	method string
	values url.Values
	photo  []byte
}

type homeReviewTestHTTP struct {
	requests  []homeReviewTestRequest
	failPhoto bool
}

func (transport *homeReviewTestHTTP) RoundTrip(req *http.Request) (*http.Response, error) {
	request := homeReviewTestRequest{method: path.Base(req.URL.Path), values: make(url.Values)}
	if media, params, _ := mime.ParseMediaType(req.Header.Get("Content-Type")); media == "multipart/form-data" {
		reader := multipart.NewReader(req.Body, params["boundary"])
		for {
			part, err := reader.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			value, err := io.ReadAll(part)
			if err != nil {
				return nil, err
			}
			if part.FileName() != "" {
				request.photo = value
			} else {
				request.values.Set(part.FormName(), string(value))
			}
		}
	} else {
		var values map[string]json.RawMessage
		if err := json.NewDecoder(req.Body).Decode(&values); err != nil {
			return nil, err
		}
		for key, raw := range values {
			var value string
			if json.Unmarshal(raw, &value) != nil {
				value = string(raw)
			}
			request.values.Set(key, value)
		}
	}
	transport.requests = append(transport.requests, request)
	if transport.failPhoto && request.method == "sendPhoto" {
		return nil, errors.New("test send failed")
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{"message_id":77}}`)), Header: make(http.Header)}, nil
}

func newHomeReviewTestApp(t *testing.T) (*App, *homeReviewTestClient, *telego.Bot, *homeReviewTestHTTP, *noteFlowState) {
	t.Helper()
	start := time.Date(2026, 12, 8, 21, 05, 0, 0, time.UTC)
	client := &homeReviewTestClient{episode: &loc.HomeReviewEpisode{
		Id: 42, Revision: 1, Decision: "pending", HomeLatitude: 30, HomeLongitude: 179.9995, HomeRadiusM: 75,
		AnchorAt: timestamppb.New(start.Add(-10 * time.Minute)), StartedAt: timestamppb.New(start), ObservedThrough: timestamppb.New(start.Add(8 * time.Minute)),
		Points: []*loc.HomeReviewPoint{
			{Latitude: 30, Longitude: -179.9994, RecordedAt: timestamppb.New(start.Add(8 * time.Minute))},
			{Latitude: 30, Longitude: 179.9994, RecordedAt: timestamppb.New(start.Add(-10 * time.Minute))},
			{Latitude: 30.001, Longitude: 179.9995, RecordedAt: timestamppb.New(start)},
		},
	}}
	state := &noteFlowState{}
	transport := &homeReviewTestHTTP{}
	bot, err := telego.NewBot("123:"+strings.Repeat("a", 35), telego.WithHTTPClient(&http.Client{Transport: transport}), telego.WithDiscardLogger())
	require.NoError(t, err)
	return &App{Cfg: &config.Config{RootID: 101, TimezoneOffsetHours: 3}, State: state, Geo: client, Logger: zap.NewNop()}, client, bot, transport, state
}

func TestHomeReviewDeliversProtectedRouteAndAcknowledgesLease(t *testing.T) {
	app, client, bot, transport, _ := newHomeReviewTestApp(t)
	found, err := app.deliverHomeReview(t.Context(), bot)
	require.NoError(t, err)
	require.True(t, found)
	require.EqualValues(t, 101, client.claimed.GetUserId())
	require.True(t, client.completed.GetRequest().GetSuccess())
	require.Equal(t, "test-lease", client.completed.GetRequest().GetLeaseToken())
	require.Len(t, transport.requests, 1)
	r := transport.requests[0]
	require.Equal(t, "sendPhoto", r.method)
	require.Equal(t, "101", r.values.Get("chat_id"))
	require.Equal(t, "true", r.values.Get("protect_content"))
	require.Contains(t, r.values.Get("reply_markup"), "gps:away:42:1")
	require.Contains(t, r.values.Get("caption"), "09.12.2026 00:05")
	preview, err := png.Decode(bytes.NewReader(r.photo))
	require.NoError(t, err)
	require.Equal(t, reviewMapWidth, preview.Bounds().Dx())
	require.Equal(t, reviewMapHeight, preview.Bounds().Dy())
	var homePixels, routePixels int
	for y := range preview.Bounds().Dy() {
		for x := range preview.Bounds().Dx() {
			pixel, _ := color.NRGBAModel.Convert(preview.At(x, y)).(color.NRGBA)
			if pixel == (color.NRGBA{R: 187, G: 230, B: 216, A: 255}) {
				homePixels++
			}
			if pixel == (color.NRGBA{R: 28, G: 83, B: 155, A: 255}) {
				routePixels++
			}
		}
	}
	require.Greater(t, homePixels, 1000)
	require.Greater(t, routePixels, 100)

	transport.failPhoto = true
	found, err = app.deliverHomeReview(t.Context(), bot)
	require.Error(t, err)
	require.True(t, found)
	require.False(t, client.completed.GetRequest().GetSuccess())
}

func TestHomeReviewPrivatePaginationAndStalePhotoButtons(t *testing.T) {
	app, client, bot, transport, _ := newHomeReviewTestApp(t)
	ctx := t.Context()
	chat := telego.Chat{ID: 101, Type: telego.ChatTypePrivate}
	command := &telego.Update{Message: &telego.Message{Chat: chat, From: &telego.User{ID: 101}}}
	app.HandleHomeReviewCommand(ctx, bot, command)
	require.Contains(t, transport.requests[0].values.Get("reply_markup"), "gps:list:42")
	require.Zero(t, client.list.GetRequest().GetBeforeId())
	callback := &telego.CallbackQuery{Message: &telego.Message{Chat: chat, MessageID: 12, Photo: []telego.PhotoSize{{FileID: "test-photo"}}}}
	require.NoError(t, app.handleHomeReviewAction(ctx, bot, callback, 101, []string{"gps", "list", "42"}))
	require.EqualValues(t, 42, client.list.GetRequest().GetBeforeId())
	require.Equal(t, "sendMessage", transport.requests[1].method)

	callback.Message.(*telego.Message).Chat.Type = telego.ChatTypeGroup
	require.NoError(t, app.handleHomeReviewAction(ctx, bot, callback, 101, []string{"gps", "away", "42", "1"}))
	require.Zero(t, client.gets)
	require.Len(t, transport.requests, 2)

	callback.Message.(*telego.Message).Chat.Type = telego.ChatTypePrivate
	require.NoError(t, app.handleHomeReviewAction(ctx, bot, callback, 101, []string{"gps", "away", "42", "1"}))
	require.Equal(t, "editMessageCaption", transport.requests[2].method)
	require.Contains(t, transport.requests[2].values.Get("reply_markup"), "gps:time:42:2")
	require.Len(t, client.changes, 1)
	require.Equal(t, "away", client.changes[0].GetRequest().GetDecision())
	require.NoError(t, app.handleHomeReviewAction(ctx, bot, callback, 101, []string{"gps", "home", "42", "1"}))
	require.Len(t, client.changes, 1)
	require.Contains(t, transport.requests[len(transport.requests)-1].values.Get("text"), resources.HomeReviewStale)
}

func TestHomeReviewCorrectsPastExitByReplyInNotesTimeZone(t *testing.T) {
	app, client, bot, transport, state := newHomeReviewTestApp(t)
	ctx := t.Context()
	chat := telego.Chat{ID: 101, Type: telego.ChatTypePrivate}
	callback := &telego.CallbackQuery{Message: &telego.Message{Chat: chat, MessageID: 14, Photo: []telego.PhotoSize{{FileID: "test-photo"}}}}
	require.NoError(t, app.handleHomeReviewAction(ctx, bot, callback, 101, []string{"gps", "time", "42", "1"}))
	require.Equal(t, tgstates.StateHomeReviewTime, state.value.State)
	require.Contains(t, transport.requests[0].values.Get("text"), "08.12.2026 23:55:00")
	require.Contains(t, transport.requests[0].values.Get("reply_markup"), "force_reply")
	reply := &telego.Update{Message: &telego.Message{Chat: chat, ReplyToMessage: &telego.Message{MessageID: 55}}}
	homeReviewStateText(app, ctx, bot, reply, 101, 101, "08.12.2026 23:58", &state.value)
	require.Empty(t, client.changes)
	reply.Message.ReplyToMessage.MessageID = 77
	homeReviewStateText(app, ctx, bot, reply, 101, 101, "08.12.2026 23:58", &state.value)
	require.Len(t, client.changes, 1)
	change := client.changes[0].GetRequest()
	require.Equal(t, "away", change.GetDecision())
	require.EqualValues(t, 1, change.GetExpectedRevision())
	require.Equal(t, time.Date(2026, 12, 8, 20, 58, 0, 0, time.UTC), change.GetExitAt().AsTime())
	require.Equal(t, tgstates.StateIdle, state.value.State)
	updated := transport.requests[len(transport.requests)-1]
	require.Equal(t, "editMessageCaption", updated.method)
	require.Contains(t, updated.values.Get("caption"), "08.12.2026 23:58")
}
