package finance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCollectChannels(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	sms := Input{Channel: "sms", Sender: "+7 (900) 000-12-34", Body: "Оплата 700 ₽", ReceivedAt: "2026-09-10T12:02:00+03:00"}
	push := Input{Channel: "push", BundleID: "ru.test.my-bank", Title: "Оплата", Subtitle: "Магазин", Body: "700 ₽", ReceivedAt: "2026-09-10T09:00:00Z"}
	require.NoError(t, s.Collect(sms))
	require.NoError(t, s.Collect(push))
	require.NoError(t, s.Collect(push))
	raw, err := os.ReadFile(filepath.Join(dir, "events.json"))
	require.NoError(t, err)
	require.NotContains(t, string(raw), "(900)")
	require.NotContains(t, string(raw), "possible_duplicate")
	list, err := s.List()
	require.NoError(t, err)
	require.Len(t, list, 2)
	require.Equal(t, "•••1234", list[0].Sender)
	require.Equal(t, list[0].Sender, list[0].Source)
	require.Equal(t, push.BundleID, list[1].Source)
	require.Equal(t, push.Title, list[1].Title)
	require.Equal(t, push.Subtitle, list[1].Subtitle)
	require.Equal(t, "expense", list[1].Kind)
	require.Equal(t, "finance", list[1].Category)
	require.Equal(t, "2026-09-10T09:02:00Z", list[0].At.Format(time.RFC3339))
	require.False(t, list[0].IngestedAt.IsZero())
	require.True(t, list[0].PossibleDuplicate)
	require.True(t, list[1].PossibleDuplicate)
	require.NoError(t, s.Delete(list[1].ID))
	push.ReceivedAt = "2026-09-10T08:59:59Z"
	require.NoError(t, s.Collect(push))
	list, err = s.List()
	require.NoError(t, err)
	require.False(t, list[0].PossibleDuplicate)
	require.False(t, list[1].PossibleDuplicate)
}

func TestCategories(t *testing.T) {
	s := New(t.TempDir())
	require.NoError(t, s.Collect(Input{Channel: "sms", Sender: "900", Body: "Ваш заказ в пункте выдачи"}))
	list, err := s.List()
	require.NoError(t, err)
	require.Equal(t, "900", list[0].Source)
	require.Equal(t, "delivery", list[0].Category)
	id := list[0].ID
	require.NoError(t, s.Label(id, "expense", 100))
	list, err = s.List()
	require.NoError(t, err)
	require.True(t, list[0].Confirmed)
	require.Equal(t, "finance", list[0].Category)
	require.NoError(t, s.Categorize(id, "delivery"))
	list, err = s.List()
	require.NoError(t, err)
	require.False(t, list[0].Confirmed)
	require.NoError(t, s.Label(id, "ignore", 0))
	list, err = s.List()
	require.NoError(t, err)
	require.Equal(t, "delivery", list[0].Category)
	require.True(t, list[0].Confirmed)
	require.ErrorIs(t, s.Categorize(id, "unknown"), ErrInvalid)
	require.ErrorIs(t, s.Categorize("missing", "other"), ErrNotFound)
}

func TestCollectValidation(t *testing.T) {
	s := New(t.TempDir())
	for _, in := range []Input{
		{Channel: "sms", Sender: "4400 0000 0000 0000", Body: "test"},
		{Channel: "push", Source: "Банк", Title: "Код", Body: "test"},
		{Channel: "push", Source: "Банк", Subtitle: "Пароль", Body: "test"},
		{Channel: "push", BundleID: "com.secret.token", Body: "test"},
		{Channel: "sms", Sender: "OTP", Body: "test"},
	} {
		require.ErrorIs(t, s.Collect(in), ErrSensitive)
	}
	for _, in := range []Input{
		{Channel: "push", Source: "app"},
		{Channel: "push", Source: "app", BundleID: "bad bundle", Body: "test"},
		{Channel: "sms", Body: "test"},
		{Channel: "mail", Source: "app", Body: "test"},
		{Channel: "sms", Sender: "900", Body: "test", ReceivedAt: "invalid"},
	} {
		require.ErrorIs(t, s.Collect(in), ErrInvalid)
	}
	require.NoError(t, s.Collect(Input{Channel: "push", Source: "Банк", Title: "С праздником!"}))
	list, err := s.List()
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, "other", list[0].Category)
}

func TestLegacyInbox(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "events.json"), []byte(`[{"id":"old","source":"WB","body":"Заказ","kind":"unknown","confirmed":false,"kopecks":0,"at":"2026-02-01T10:00:00Z"}]`), 0600))
	var in Input
	require.NoError(t, json.Unmarshal([]byte(`{"source":"Ozon","body":"Промо"}`), &in))
	require.NoError(t, s.Collect(in))
	list, err := s.List()
	require.NoError(t, err)
	require.Len(t, list, 2)
	for _, e := range list {
		require.Equal(t, "finance", e.Category)
		require.Equal(t, "legacy", e.Channel)
		require.Equal(t, e.At, e.IngestedAt)
	}
}
