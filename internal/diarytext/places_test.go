package diarytext

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRankPlaces(t *testing.T) {
	history := []PlaceStat{
		{Label: "Дом", Visits: 100, NearestDays: 1, SameWeekday: 12},
		{Label: "Аксиом", Visits: 1, NearestDays: 90},
		{Label: "Москва", Visits: 2, NearestDays: 30},
		{Label: "Работа", Visits: 5, NearestDays: 3},
	}
	for _, tc := range []struct{ text, first string }{
		{"", "Дом"},
		{"Весь вечер провёл в Аксиоме. Потом зашёл в кафе «Волна».", "Аксиом"},
		{"из МОСКВЫ прилетели поздно", "Москва"},
		{"Сегодня был в офисе.", "Работа"},
		{"Вокзал. Аксиоматика.", "Дом"},
	} {
		got := RankPlaces(tc.text, PeopleIndex(nil).Places(tc.text).Values, history)
		require.Equal(t, tc.first, got[0], tc.text)
		require.ElementsMatch(t, []string{"Дом", "Аксиом", "Москва", "Работа"}, got[:4])
		require.NotContains(t, got, "Аксиоме")
	}
	got := RankPlaces("В Москве", []string{"Москве", "Пляж", "Дом", "пляж"}, history)
	require.Equal(t, []string{"Москва", "Дом", "Работа", "Аксиом", "Пляж"}, got)
	require.Equal(t, []string{"Пляж"}, RankPlaces("", []string{"Пляж"}, nil))
}

func TestPlaceRankingSignals(t *testing.T) {
	history := []PlaceStat{
		{Label: "Б", Visits: 2, NearestDays: 90},
		{Label: "А", Visits: 2, NearestDays: 90},
		{Label: "Рядом", Visits: 2, NearestDays: 1},
		{Label: "По четвергам", Visits: 2, NearestDays: 90, SameWeekday: 1},
		{Label: "Часто", Visits: 5, NearestDays: 90},
	}
	require.Equal(t, []string{"Рядом", "Часто", "По четвергам", "А", "Б"}, RankPlaces("", nil, history))
	history = []PlaceStat{
		{Label: "Зал", Visits: 3, NearestDays: 10},
		{Label: "Зелёный парк", Visits: 1, NearestDays: 10},
		{Label: "ЗЕЛЕНЫЙ  ПАРК", Visits: 1, NearestDays: 10},
	}
	require.Equal(t, []string{"Зелёный парк", "Зал"}, RankPlaces("Был на вокзале, потом в Зелёном парке", nil, history))
	require.Equal(t, []string{"Зал", "Зелёный парк"}, RankPlaces("Утром ходил в парк.", nil, history))
}
