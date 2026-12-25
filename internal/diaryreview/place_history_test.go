package diaryreview

import (
	"testing"

	"github.com/stretchr/testify/require"
	"notes-bot/internal/diarytext"
)

func TestPlaceHistory(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	require.NoError(t, s.Migrate(ctx))
	_, err := s.PlaceHistory(ctx, "bad")
	require.ErrorIs(t, err, ErrInvalid)
	save := func(date, value, expected string) Action {
		t.Helper()
		a := dailyAnswer(KindPlaces, value)
		a.Date = date
		require.NoError(t, s.EditDay(ctx, a, expected))
		return a
	}
	const day = "08-Jan-2026"
	save(day, `["Текущий"]`, "")
	first := save("01-Jan-2026", `["Старое"]`, "")
	save(first.Date, `["Парк","Музей"]`, first.Key)
	save("09-Jan-2026", `["Парк"]`, "")
	undone := save("06-Jan-2026", `["Отменено"]`, "")
	require.NoError(t, s.Apply(ctx, undo(undone)))
	changed := save("03-Jan-2026", `["Не актуально"]`, "")
	save(changed.Date, "none", changed.Key)
	save("04-Jan-2026", "unknown", "")
	later := dailyAnswer(KindPlaces, "")
	later.Date, later.Op = "05-Jan-2026", "later"
	require.NoError(t, s.Apply(ctx, later))
	require.NoError(t, s.Apply(ctx, dailyAnswer(KindPeople, `["Имя"]`)))
	require.NoError(t, s.Apply(ctx, sample()))
	got, err := s.PlaceHistory(ctx, day)
	require.NoError(t, err)
	require.Equal(t, []diarytext.PlaceStat{
		{Label: "Парк", Visits: 2, NearestDays: 1, SameWeekday: 1},
		{Label: "Музей", Visits: 1, NearestDays: 7, SameWeekday: 1},
	}, got)
}
