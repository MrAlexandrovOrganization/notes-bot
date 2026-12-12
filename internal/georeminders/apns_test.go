package georeminders

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	pb "notes-bot/proto/georeminders/v1"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func mockAPNS(t *testing.T, handler roundTripFunc) *APNS {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	return &APNS{key: key, keyID: "test-key", team: "test-team", topic: "test.notes", http: &http.Client{Transport: handler}}
}

func TestAPNSAlert(t *testing.T) {
	expiresAt := time.Now().Add(time.Minute).Truncate(time.Second)
	var authorization string
	a := mockAPNS(t, func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "api.sandbox.push.apple.com", req.URL.Host)
		require.Equal(t, "/3/device/aabb", req.URL.Path)
		require.Equal(t, http.MethodPost, req.Method)
		require.Equal(t, "test.notes", req.Header.Get("apns-topic"))
		require.Equal(t, "alert", req.Header.Get("apns-push-type"))
		require.Equal(t, "geo-42", req.Header.Get("apns-collapse-id"))
		require.Equal(t, "10", req.Header.Get("apns-priority"))
		require.Equal(t, strconv.FormatInt(expiresAt.Unix(), 10), req.Header.Get("apns-expiration"))
		var payload apnsPayload
		require.NoError(t, json.NewDecoder(req.Body).Decode(&payload))
		require.Equal(t, "geo_reminder", payload.Kind)
		require.Equal(t, "default", payload.APS.Sound)
		require.Equal(t, "Напоминание", payload.APS.Alert.Title)
		require.Equal(t, "Дом", payload.APS.Alert.Body)
		got := req.Header.Get("authorization")
		if authorization != "" {
			require.Equal(t, authorization, got)
		}
		authorization = got
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	})
	device := pushDevice{environment: "development", token: "aabb"}
	for range 2 {
		res, err := a.send(t.Context(), device, 42, "Напоминание", "Дом", expiresAt)
		require.NoError(t, err)
		require.False(t, res.inactive)
	}
	signed, ok := strings.CutPrefix(authorization, "bearer ")
	require.True(t, ok)
	parts := strings.Split(signed, ".")
	require.Len(t, parts, 3)
	decode := base64.RawURLEncoding.DecodeString
	header, err := decode(parts[0])
	require.NoError(t, err)
	require.JSONEq(t, `{"alg":"ES256","kid":"test-key"}`, string(header))
	claims, err := decode(parts[1])
	require.NoError(t, err)
	var claim struct {
		Issuer string `json:"iss"`
		At     int64  `json:"iat"`
	}
	require.NoError(t, json.Unmarshal(claims, &claim))
	require.Equal(t, "test-team", claim.Issuer)
	require.WithinDuration(t, time.Now(), time.Unix(claim.At, 0), time.Second)
	signature, err := decode(parts[2])
	require.NoError(t, err)
	require.Len(t, signature, 64)
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	require.True(t, ecdsa.Verify(&a.key.PublicKey, digest[:],
		new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])))
}

func TestAPNSResponseAndRedaction(t *testing.T) {
	const token = "789abc"
	tests := []struct {
		name      string
		code      int
		response  string
		inactive  bool
		timestamp int64
		wantError bool
	}{
		{name: "unregistered", code: 410, response: `{"reason":"Unregistered","timestamp":1000}`, inactive: true, timestamp: 1000},
		{name: "bad token", code: 400, response: `{"reason":"BadDeviceToken"}`, inactive: true},
		{name: "auth failure retains registration", code: 403, response: `{"reason":"InvalidProviderToken"}`, wantError: true},
		{name: "provider unavailable", code: 503, response: `{"reason":"ServiceUnavailable"}`, wantError: true},
		{name: "network failure", wantError: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			a := mockAPNS(t, func(req *http.Request) (*http.Response, error) {
				require.Equal(t, "api.push.apple.com", req.URL.Host)
				if test.code == 0 {
					return nil, errors.New(req.URL.String())
				}
				return &http.Response{StatusCode: test.code, Body: io.NopCloser(strings.NewReader(test.response))}, nil
			})
			res, err := a.send(t.Context(), pushDevice{environment: "production", token: token}, 42, "Reminder", "Home", time.Now().Add(time.Minute))
			if test.wantError {
				require.Error(t, err)
				require.NotContains(t, err.Error(), token)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, test.inactive, res.inactive)
			if test.timestamp > 0 {
				require.Equal(t, test.timestamp, res.inactiveAt.UnixMilli())
			}
		})
	}
}

func TestAPNSPayloadLimit(t *testing.T) {
	data, err := geoPushPayload(strings.Repeat("ё", 100), strings.Repeat("\x00", 1000))
	require.NoError(t, err)
	require.LessOrEqual(t, len(data), apnsPayloadMax)
	var payload apnsPayload
	require.NoError(t, json.Unmarshal(data, &payload))
	require.True(t, utf8.ValidString(payload.APS.Alert.Title))
	require.True(t, strings.HasSuffix(payload.APS.Alert.Body, "…"))
}

func TestPushRegistrationAndDurableReceipts(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	expiry := time.Now().Add(time.Hour)
	const userID = 101
	require.NoError(t, store.RegisterPushDevice(ctx, userID, "old-session", "aabb", "development", expiry))
	require.NoError(t, store.RegisterPushDevice(ctx, userID, "session", "aabb", "development", expiry))
	require.NoError(t, store.RegisterPushDevice(ctx, userID, "other-session", "bbcc", "production", expiry))
	require.NoError(t, store.RegisterPushDevice(ctx, userID, "removed", "ccdd", "production", expiry))
	require.NoError(t, store.RevokePushDevice(ctx, userID, "removed", expiry))
	require.ErrorIs(t, store.RegisterPushDevice(ctx, userID, "removed", "ccdd", "production", expiry), ErrInvalidPushDevice)
	require.NoError(t, store.DeletePushDevice(ctx, userID, "old-session"))
	require.ErrorIs(t, store.RegisterPushDevice(ctx, userID, "session", "secret token", "development", expiry), ErrInvalidPushDevice)

	rule := &pb.Rule{PlaceId: uuid.NewString(), Title: "Test", Transition: "entered", Repeat: "always"}
	require.NoError(t, validateRule(rule))
	require.NoError(t, store.Create(ctx, userID, rule, uuid.NewString()))
	var eventID int64
	require.NoError(t, store.Pool.QueryRow(ctx, `
		INSERT INTO geo_deliveries(rule_id,event_sequence,user_id,title,place_name,transition,expires_at)
		VALUES($1,1,$2,'test','test','entered',$3) RETURNING id`, rule.Id, userID, expiry).Scan(&eventID))

	calls := map[string]int{}
	a := mockAPNS(t, func(req *http.Request) (*http.Response, error) {
		calls[req.URL.Path]++
		switch req.URL.Path {
		case "/3/device/aabb":
			return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
		case "/3/device/bbcc":
			if calls[req.URL.Path] == 1 {
				return nil, errors.New("temporary")
			}
			return &http.Response{StatusCode: 410, Body: io.NopCloser(strings.NewReader(`{"reason":"Unregistered","timestamp":0}`))}, nil
		default:
			t.Fatal("sent to a signed-out device")
			return nil, nil
		}
	})
	require.Error(t, store.SendPush(ctx, a, eventID, userID, "Reminder", "Home", expiry))
	require.NoError(t, store.SendPush(ctx, a, eventID, userID, "Reminder", "Home", expiry))
	require.NoError(t, store.SendPush(ctx, a, eventID, userID, "Reminder", "Home", expiry))
	require.Equal(t, map[string]int{"/3/device/aabb": 1, "/3/device/bbcc": 2}, calls)
}
