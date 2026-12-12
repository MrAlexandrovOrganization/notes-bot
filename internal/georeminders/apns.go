package georeminders

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	apnsDevelopment = "https://api.sandbox.push.apple.com"
	apnsProduction  = "https://api.push.apple.com"
	apnsPayloadMax  = 4096
)

type APNS struct {
	key   *ecdsa.PrivateKey
	keyID string
	team  string
	topic string
	http  *http.Client

	mu        sync.Mutex
	signedAt  time.Time
	signedJWT string
}

func NewAPNSFromEnv() (*APNS, error) {
	file := os.Getenv("APNS_KEY_FILE")
	keyID := os.Getenv("APNS_KEY_ID")
	team := os.Getenv("APNS_TEAM_ID")
	topic := os.Getenv("APNS_TOPIC")
	if file == "" && keyID == "" && team == "" && topic == "" {
		return nil, nil
	}
	if file == "" || keyID == "" || team == "" || topic == "" {
		return nil, errors.New("APNS_KEY_FILE, APNS_KEY_ID, APNS_TEAM_ID and APNS_TOPIC must be configured together")
	}
	keyBytes, err := os.ReadFile(file)
	if err != nil {
		return nil, errors.New("APNs signing key is unreadable")
	}
	block, _ := pem.Decode(keyBytes)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, errors.New("APNs signing key must be a PKCS#8 private key")
	}
	privateKey, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("APNs signing key is invalid")
	}
	key, ok := privateKey.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, errors.New("APNs signing key must use P-256")
	}
	return &APNS{
		key: key, keyID: keyID, team: team, topic: topic,
		http: &http.Client{
			Timeout: 8 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

func (a *APNS) providerToken(now time.Time) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.signedJWT != "" && now.Sub(a.signedAt) < 50*time.Minute {
		return a.signedJWT, nil
	}
	header, err := json.Marshal(map[string]string{"alg": "ES256", "kid": a.keyID})
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(struct {
		Issuer   string `json:"iss"`
		IssuedAt int64  `json:"iat"`
	}{a.team, now.Unix()})
	if err != nil {
		return "", err
	}
	encode := base64.RawURLEncoding.EncodeToString
	unsigned := encode(header) + "." + encode(claims)
	digest := sha256.Sum256([]byte(unsigned))
	r, s, err := ecdsa.Sign(rand.Reader, a.key, digest[:])
	if err != nil {
		return "", errors.New("could not sign APNs provider token")
	}
	var signature [64]byte
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])
	a.signedAt = now
	a.signedJWT = unsigned + "." + encode(signature[:])
	return a.signedJWT, nil
}

type apnsOutcome struct {
	inactive   bool
	inactiveAt time.Time
}

type apnsAlert struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

type apnsPayload struct {
	APS struct {
		Alert apnsAlert `json:"alert"`
		Sound string    `json:"sound"`
	} `json:"aps"`
	Kind string `json:"kind"`
}

func geoPushPayload(title, body string) ([]byte, error) {
	payload := apnsPayload{Kind: "geo_reminder"}
	payload.APS.Sound = "default"
	payload.APS.Alert = apnsAlert{Title: title, Body: body}
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(payload); err != nil {
		return nil, err
	}
	if data.Len() <= apnsPayloadMax {
		return data.Bytes(), nil
	}

	// Limit by UTF-8 bytes before re-encoding. An escaped input byte can
	// consume as many as six payload bytes.
	payload.APS.Alert = apnsAlert{Title: apnsPreview(title, 150), Body: apnsPreview(body, 450)}
	data.Reset()
	if err := encoder.Encode(payload); err != nil {
		return nil, err
	}
	return data.Bytes(), nil
}

func apnsPreview(value string, maxBytes int) string {
	if len(value) <= maxBytes {
		return value
	}
	const ellipsis = "…"
	end := maxBytes - len(ellipsis)
	for !utf8.RuneStart(value[end]) {
		end--
	}
	return value[:end] + ellipsis
}

func (a *APNS) send(ctx context.Context, device pushDevice, eventID int64, title, body string, expiresAt time.Time) (apnsOutcome, error) {
	var outcome apnsOutcome
	jwt, err := a.providerToken(time.Now())
	if err != nil {
		return outcome, err
	}
	data, err := geoPushPayload(title, body)
	if err != nil {
		return outcome, err
	}
	server := apnsProduction
	if device.environment == "development" {
		server = apnsDevelopment
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+"/3/device/"+device.token, bytes.NewReader(data))
	if err != nil {
		return outcome, errors.New("could not build APNs request")
	}
	req.Header.Set("authorization", "bearer "+jwt)
	req.Header.Set("content-type", "application/json")
	req.Header.Set("apns-topic", a.topic)
	req.Header.Set("apns-push-type", "alert")
	req.Header.Set("apns-priority", "10")
	req.Header.Set("apns-expiration", strconv.FormatInt(expiresAt.Unix(), 10))
	req.Header.Set("apns-collapse-id", "geo-"+strconv.FormatInt(eventID, 10))
	resp, err := a.http.Do(req)
	if err != nil {
		// net/http errors can contain the device token in the URL.
		return outcome, errors.New("APNs request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return outcome, nil
	}

	var response struct {
		Reason    string `json:"reason"`
		Timestamp int64  `json:"timestamp"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&response); err != nil {
		return outcome, fmt.Errorf("APNs returned HTTP %d", resp.StatusCode)
	}
	switch {
	case resp.StatusCode == http.StatusGone:
		outcome.inactive = true
		if response.Timestamp > 0 {
			outcome.inactiveAt = time.UnixMilli(response.Timestamp)
		}
		return outcome, nil
	case resp.StatusCode == http.StatusBadRequest && response.Reason == "BadDeviceToken":
		outcome.inactive = true
		return outcome, nil
	case resp.StatusCode == http.StatusRequestEntityTooLarge:
		// The alert cannot get smaller by retrying. Unexpected provider
		// configuration errors retain the device and surface for retry.
		return outcome, nil
	default:
		return outcome, fmt.Errorf("APNs returned HTTP %d", resp.StatusCode)
	}
}
