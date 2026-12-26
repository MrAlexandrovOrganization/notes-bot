package diaryreview

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func dailyAnswer(kind, value string) Action {
	a := sample()
	a.Kind, a.Value = kind, value
	return a
}

func TestDayInput(t *testing.T) {
	ctx := t.Context()
	s := New(nil)
	days, err := s.Daily(ctx, nil)
	require.NoError(t, err)
	require.Empty(t, days)
	for _, date := range []string{"29-Feb-2023", "29-feb-2024", "01-Jan-0000", "2024-01-30"} {
		_, err = s.Daily(ctx, []string{"29-Feb-2024", date})
		require.ErrorIs(t, err, ErrInvalid)
	}
	require.ErrorIs(t, s.EditDay(ctx, sample(), ""), ErrInvalid)
	a := dailyAnswer(KindPeople, "none")
	require.ErrorIs(t, s.EditDay(ctx, a, "bad key"), ErrInvalid)
	require.ErrorIs(t, s.EditDay(ctx, undo(a), uuid.NewString()), ErrInvalid)
	a.Op, a.Value, a.Deferred = "later", "", true
	require.ErrorIs(t, s.EditDay(ctx, a, ""), ErrInvalid)
	body, err := json.Marshal(a)
	require.NoError(t, err)
	require.NotContains(t, strings.ToLower(string(body)), "deferred")
}

func TestEditDayAcrossRevisions(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	require.NoError(t, s.Migrate(ctx))
	old := dailyAnswer(KindPeople, `["Анна"]`)
	otherDay := dailyAnswer(KindPeople, "unknown")
	otherDay.Date, otherDay.ID = "01-Mar-2024", strings.Repeat("c", 64)
	place := dailyAnswer(KindPlaces, "none")
	place.ID = strings.Repeat("d", 64)
	for _, a := range []Action{old, otherDay, place, sample()} {
		require.NoError(t, s.Apply(ctx, a))
	}
	edited := dailyAnswer(KindPeople, `["Анна","Дима"]`)
	edited.ID, edited.Revision = strings.Repeat("e", 64), strings.Repeat("f", 64)
	require.ErrorIs(t, s.Apply(ctx, edited), ErrConflict)
	require.ErrorIs(t, s.EditDay(ctx, edited, ""), ErrConflict)
	require.ErrorIs(t, s.EditDay(ctx, edited, place.Key), ErrConflict)
	require.NoError(t, s.EditDay(ctx, edited, old.Key))
	require.NoError(t, s.EditDay(ctx, edited, old.Key))
	done, err := s.Replay(ctx, edited)
	require.NoError(t, err)
	require.True(t, done)
	changed := edited
	changed.Value = "none"
	require.ErrorIs(t, s.EditDay(ctx, changed, edited.Key), ErrConflict)
	changed.Key = uuid.NewString()
	require.ErrorIs(t, s.EditDay(ctx, changed, old.Key), ErrConflict)
	require.ErrorIs(t, s.Apply(ctx, undo(old)), ErrConflict)
	require.ErrorIs(t, s.EditDay(ctx, undo(old), old.Key), ErrConflict)

	days, err := s.Daily(ctx, []string{old.Date, otherDay.Date, "02-Mar-2024", old.Date})
	require.NoError(t, err)
	require.Equal(t, map[string]map[string]Action{
		old.Date:      {KindPeople: edited, KindPlaces: place},
		otherDay.Date: {KindPeople: otherDay},
	}, days)
	clear := undo(edited)
	require.NoError(t, s.EditDay(ctx, clear, edited.Key))
	require.NoError(t, s.EditDay(ctx, clear, edited.Key))
	require.ErrorIs(t, s.EditDay(ctx, undo(clear), clear.Key), ErrConflict)
	require.NoError(t, s.EditDay(ctx, edited, old.Key)) // Retry after a newer action.
	days, err = s.Daily(ctx, []string{old.Date})
	require.NoError(t, err)
	require.Equal(t, map[string]map[string]Action{old.Date: {KindPeople: clear, KindPlaces: place}}, days)
	require.ErrorIs(t, s.EditDay(ctx, changed, ""), ErrConflict)
	require.NoError(t, s.EditDay(ctx, changed, clear.Key))
}

func TestDailyDeferralAcrossRevisions(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	require.NoError(t, s.Migrate(ctx))
	later := dailyAnswer(KindPlaces, "")
	later.Op = "later"
	require.NoError(t, s.Apply(ctx, later))
	newer := dailyAnswer(KindPlaces, "none")
	newer.ID, newer.Revision = strings.Repeat("c", 64), strings.Repeat("d", 64)
	require.ErrorIs(t, s.Apply(ctx, newer), ErrConflict)
	days, err := s.Daily(ctx, []string{later.Date})
	require.NoError(t, err)
	require.True(t, days[later.Date][KindPlaces].Deferred)
	require.NoError(t, s.EditDay(ctx, undo(later), later.Key))
	later.Key = uuid.NewString()
	require.NoError(t, s.Apply(ctx, later))
	_, err = s.pool.Exec(ctx, "UPDATE mobile_diary_review_actions SET created_at=now()-interval '24 hours' WHERE action_key=$1", later.Key)
	require.NoError(t, err)
	days, err = s.Daily(ctx, []string{later.Date})
	require.NoError(t, err)
	require.Equal(t, later, days[later.Date][KindPlaces])
	require.NoError(t, s.Apply(ctx, newer))
	require.ErrorIs(t, s.Apply(ctx, undo(later)), ErrConflict)
}

func TestConcurrentReviewAndDayEdit(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	require.NoError(t, s.Migrate(ctx))
	card, editor := dailyAnswer(KindPeople, "none"), dailyAnswer(KindPeople, "unknown")
	editor.ID, editor.Revision = strings.Repeat("c", 64), strings.Repeat("d", 64)
	start := make(chan struct{})
	fromCard, fromEditor := make(chan error, 1), make(chan error, 1)
	go func() { <-start; fromCard <- s.Apply(ctx, card) }()
	go func() { <-start; fromEditor <- s.EditDay(ctx, editor, "") }()
	close(start)
	cardErr, editErr := <-fromCard, <-fromEditor
	want := card
	if cardErr == nil {
		require.ErrorIs(t, editErr, ErrConflict)
	} else {
		require.ErrorIs(t, cardErr, ErrConflict)
		require.NoError(t, editErr)
		want = editor
	}
	days, err := s.Daily(ctx, []string{card.Date})
	require.NoError(t, err)
	require.Equal(t, want, days[card.Date][KindPeople])
}

func TestDailyUndoTargetAfterNewerEdit(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	require.NoError(t, s.Migrate(ctx))
	original := dailyAnswer(KindPlaces, `["Парк"]`)
	require.NoError(t, s.EditDay(ctx, original, ""))
	clear := undo(original)
	require.NoError(t, s.EditDay(ctx, clear, original.Key))
	latest := dailyAnswer(KindPlaces, `["Музей"]`)
	require.NoError(t, s.EditDay(ctx, latest, clear.Key))
	retry := clear
	retry.ID, retry.Revision = strings.Repeat("c", 64), strings.Repeat("d", 64)
	bound, err := s.BindDayUndo(ctx, retry)
	require.NoError(t, err)
	done, err := s.Replay(ctx, bound)
	require.NoError(t, err)
	require.True(t, done)
	retry.Target = latest.Key
	bound, err = s.BindDayUndo(ctx, retry)
	require.NoError(t, err)
	_, err = s.Replay(ctx, bound)
	require.ErrorIs(t, err, ErrConflict)
	retry.Kind = KindPeople
	_, err = s.BindDayUndo(ctx, retry)
	require.ErrorIs(t, err, ErrConflict)
	require.ErrorIs(t, s.EditDay(ctx, undo(original), original.Key), ErrConflict)
	days, err := s.Daily(ctx, []string{latest.Date})
	require.NoError(t, err)
	require.Equal(t, latest, days[latest.Date][KindPlaces])
}
