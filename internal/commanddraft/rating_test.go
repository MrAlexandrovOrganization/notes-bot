package commanddraft

import (
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestDayRating(t *testing.T) {
	now := time.Date(2027, 1, 1, 4, 16, 0, 0, time.UTC)
	for _, tc := range []struct {
		text, date string
		value      int
	}{
		{"Поставь сегодняшнему дню оценку 7.", "2027-01-01", 7},
		{"Оцени сегодняшний день на семёрку.", "2027-01-01", 7},
		{"Вчера было на восемь из десяти.", "2026-12-31", 8},
		{"Измени вчерашнюю оценку на шесть.", "2026-12-31", 6},
		{"Поставь оценку дня 0", "2027-01-01", 0},
		{"Оценка за позавчера 10/10", "2026-12-30", 10},
	} {
		d := Parse(tc.text, now, 0)
		require.Equal(t, "set_rating", d.Kind, tc.text)
		require.Equal(t, &tc.value, d.Rating)
		require.Equal(t, tc.date, d.Date)
	}
	for _, text := range []string{"Убери оценку за сегодня", "Удали сегодняшнюю оценку", "Сбрось оценку дня"} {
		require.Equal(t, "clear_rating", Parse(text, now, 0).Kind)
	}
	for _, text := range []string{"Не удаляй оценку", "Поставь оценку 11", "Поставь оценку -1", "Оценка 7.5", "Оценка дня 7 или 8", "Поставь оценку сегодня и вчера 6", "Оценка фильма 7", "Убери оценку 0", "Оцени день на 7?", "Оценка 7 из 9", "Оценка на завтра 5"} {
		require.Equal(t, "unknown", Parse(text, now, 0).Kind, text)
	}
	require.Equal(t, "reminder", Parse("Напомни завтра поставить оценку дня", now, 0).Kind)
}
