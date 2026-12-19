package finance

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSuggest(t *testing.T) {
	for _, c := range []struct {
		body, kind string
		amount     int64
	}{
		{"Покупка 2 490,20 ₽. OZON. Доступно 12 350 ₽", "expense", 249020},
		{"Списание 147.5 RUB", "expense", 14750},
		{"Оплата 999руб.", "expense", 99900},
		{"Зачислено 2 000 р.", "income", 200000},
		{"Перевод по СБП 15000 ₽", "transfer", 1500000},
		{"Возврат покупки 5 ₽", "refund", 500},
		{"Не удалось оплатить 1 ₽", "unknown", 100},
		{"Ваш заказ готов", "unknown", 0},
		{"Покупка. Баланс: 100 ₽", "unknown", 0},
		{"Оплата 9999999999999999999999 ₽", "unknown", 0},
	} {
		k, n := suggest(c.body)
		require.Equal(t, c.kind, k, c.body)
		require.Equal(t, c.amount, n, c.body)
	}
}

func TestSensitive(t *testing.T) {
	require.False(t, sensitive("Входящий перевод 1200 ₽"))
	require.True(t, sensitive("Для входа в банк 1234"))
	dir := t.TempDir()
	s := New(dir)
	for _, body := range []string{"123456", "код 654321", "Ко\u200bд 123", "Никому не сообщайте 123456", "Пароль на вход", "OTP 5556", "Your code is 1234", "PIN: 4123", "Подтвердите оплату 150 ₽", "https://example.org/auth", "0000 0000 0000 0000", "Ваш CVV"} {
		require.ErrorIs(t, s.Add("Банк", body), ErrSensitive, body)
		require.ErrorIs(t, s.Add(body, "Покупка"), ErrSensitive)
	}
	for _, body := range []string{"   ", strings.Repeat("x", 2049), "\x00"} {
		require.ErrorIs(t, s.Add("Банк", body), ErrInvalid)
	}
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries)
}

func TestInbox(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	now := time.Now()
	s.now = func() time.Time { return now }
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := s.Add("Т-Банк", "Покупка 250 ₽"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	now = now.Add(10 * time.Second)
	require.NoError(t, s.Add("Т-Банк", "Покупка 250 ₽"))
	require.NoError(t, s.Add("WB", "Покупка 250 ₽"))
	now = now.Add(time.Second)
	require.NoError(t, s.Add("Т-Банк", "Покупка 250 ₽"))
	s = New(dir)
	list, err := s.List()
	require.NoError(t, err)
	require.Len(t, list, 3)
	require.Equal(t, now.UTC(), list[0].At)
	require.Equal(t, "WB", list[1].Source)
	require.False(t, list[0].Confirmed)
	id := list[0].ID
	require.NotEmpty(t, id)
	require.ErrorIs(t, s.Label(id, "other", 1), ErrInvalid)
	require.ErrorIs(t, s.Label(id, "expense", -1), ErrInvalid)
	require.ErrorIs(t, s.Label(id, "expense", maxKopecks+1), ErrInvalid)
	require.NoError(t, s.Label(id, "transfer", 100))
	list, err = s.List()
	require.NoError(t, err)
	require.Equal(t, "transfer", list[0].Kind)
	require.True(t, list[0].Confirmed)
	require.EqualValues(t, 100, list[0].Kopecks)
	require.NoError(t, s.Label(id, "ignore", 100))
	list, err = s.List()
	require.NoError(t, err)
	require.Zero(t, list[0].Kopecks)
	require.NoError(t, s.Delete(id))
	require.ErrorIs(t, s.Delete(id), ErrNotFound)
	list, err = s.List()
	require.NoError(t, err)
	require.Len(t, list, 2)
}

func TestToken(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	first, err := s.Token()
	require.NoError(t, err)
	require.Len(t, first, 64)
	info, err := os.Stat(filepath.Join(dir, "token"))
	require.NoError(t, err)
	require.EqualValues(t, 0600, info.Mode().Perm())
	same, err := New(dir).Token()
	require.NoError(t, err)
	require.Equal(t, first, same)
	next, err := s.Rotate()
	require.NoError(t, err)
	require.NotEqual(t, first, next)
	stored, err := s.Token()
	require.NoError(t, err)
	require.Equal(t, next, stored)
}

func TestCorruptInbox(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.json")
	require.NoError(t, os.WriteFile(path, []byte("{"), 0600))
	require.Error(t, New(dir).Add("WB", "Покупка"))
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "{", string(b))
}
