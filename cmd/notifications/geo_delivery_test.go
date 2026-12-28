package main

import (
	"testing"

	"github.com/stretchr/testify/require"

	"notes-bot/internal/georeminders"
)

func TestGeoDeliveryRoutes(t *testing.T) {
	for _, tc := range []struct {
		name, telegramSetting string
		apns, telegram, kafka bool
	}{
		{"legacy default", "", false, true, false},
		{"Notes only", "false", false, false, true},
		{"legacy explicit", "true", false, true, false},
		{"APNs default", "", true, false, true},
		{"APNs only", "false", true, false, true},
		{"APNs and Telegram", "true", true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GEO_TELEGRAM_ENABLED", tc.telegramSetting)
			server := &georeminders.Server{}
			configureGeoDelivery(server, tc.apns)
			require.Equal(t, tc.apns, server.PushEnabled)
			require.Equal(t, tc.telegram, server.TelegramDelivery)
			require.Equal(t, tc.kafka, server.KafkaDelivery)
		})
	}
}
