package diaryreview

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestDailyValidation(t *testing.T) {
	a := sample()
	legacy, err := json.Marshal(a)
	require.NoError(t, err)
	require.NotContains(t, string(legacy), `"kind"`)
	a.Value = `["Анна"]`
	require.ErrorIs(t, Validate(a), ErrInvalid)

	names := make([]string, 51)
	for i := range names {
		names[i] = strconv.Itoa(i)
	}
	fifty, err := json.Marshal(names[:50])
	require.NoError(t, err)
	tooMany, err := json.Marshal(names)
	require.NoError(t, err)
	for _, kind := range []string{KindPeople, KindPlaces} {
		a.Kind = kind
		for _, value := range []string{
			"none", "unknown", string(fifty), `["Анна","Кафе \"Сад\""]`, `["\uD83D\uDE00", "\\ud800"]`,
			`["` + strings.Repeat("😃", 120) + `"]`,
		} {
			a.Value = value
			require.NoError(t, Validate(a), value)
			require.NoError(t, Validate(undo(a)))
		}
		for _, value := range []string{
			"idea", "", "null", `"Анна"`, "{}", "[]", "[null]", "[1]", `[""]`, `[" "]`,
			`[" Анна"]`, `["Анна\u00a0"]`, `["а\nб"]`, `["а\u0085б"]`, `["а\u0000б"]`,
			`["Анна","АННА"]`, `["А","\u0410"]`, `["\ud800"]`, `["\udc00"]`, `["\ud800a\udc00"]`,
			`["` + strings.Repeat("😃", 121) + `"]`, string(tooMany), `["Анна"] []`,
		} {
			a.Value = value
			require.ErrorIs(t, Validate(a), ErrInvalid, value)
		}
		a.Op, a.Value = "later", ""
		require.NoError(t, Validate(a))
		a.Value = "none"
		require.ErrorIs(t, Validate(a), ErrInvalid)
		u := undo(a)
		u.Value = "unknown"
		require.ErrorIs(t, Validate(u), ErrInvalid)
		a.Op = "answer"
	}
	a.Kind = "other"
	require.ErrorIs(t, Validate(a), ErrInvalid)
	require.ErrorIs(t, Validate(undo(a)), ErrInvalid)
	a.Op, a.Value = "later", ""
	require.ErrorIs(t, Validate(a), ErrInvalid)
}

func TestMigrateFromParagraphs(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	_, err := s.pool.Exec(ctx, prepare+initial)
	require.NoError(t, err)
	require.ErrorIs(t, s.CheckSchema(ctx), errSchema)

	insertLegacy := func(a Action) {
		t.Helper()
		_, err := s.pool.Exec(ctx, `INSERT INTO mobile_diary_review_actions
			(action_key, paragraph_id, note_date, revision, op, value, target)
			VALUES ($1, $2, $3, $4, $5, $6, nullif($7::text,'')::uuid)`, a.args()[:7]...)
		require.NoError(t, err)
	}
	a := sample()
	insertLegacy(a)
	require.NoError(t, s.Migrate(ctx))
	require.NoError(t, s.CheckSchema(ctx))
	var base int
	require.NoError(t, s.pool.QueryRow(ctx, "SELECT max(version) FROM mobile_diary_review_migrations").Scan(&base))
	require.Equal(t, 1, base)
	replayed, err := s.Replay(ctx, a)
	require.NoError(t, err)
	require.True(t, replayed)
	require.NoError(t, s.Apply(ctx, undo(a)))
	after := sample()
	insertLegacy(after)
	replayed, err = s.Replay(ctx, after)
	require.NoError(t, err)
	require.True(t, replayed)

	_, err = s.pool.Exec(ctx, "INSERT INTO mobile_diary_review_daily_migrations(version) VALUES(3)")
	require.NoError(t, err)
	require.ErrorIs(t, s.Migrate(ctx), errSchema)
	require.ErrorIs(t, s.CheckSchema(ctx), errSchema)
}

func TestDailyDecisions(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	require.NoError(t, s.Migrate(ctx))
	tag := sample()
	people := sample()
	people.ID, people.Kind, people.Value = strings.Repeat("c", 64), KindPeople, `["Анна","Дима"]`
	places := sample()
	places.ID, places.Kind, places.Value = strings.Repeat("d", 64), KindPlaces, `["Кафе \"Сад\""]`
	for _, a := range []Action{tag, people, places} {
		require.NoError(t, s.Apply(ctx, a))
	}
	require.NoError(t, s.Migrate(ctx))
	replayed, err := s.Replay(ctx, people)
	require.NoError(t, err)
	require.True(t, replayed)
	wrong := people
	wrong.Value = `["Анна"]`
	require.ErrorIs(t, s.Apply(ctx, wrong), ErrConflict)
	wrong = people
	wrong.Kind = KindPlaces
	_, err = s.Replay(ctx, wrong)
	require.ErrorIs(t, err, ErrConflict)
	require.ErrorIs(t, s.Apply(ctx, undo(wrong)), ErrConflict)
	require.NoError(t, s.Apply(ctx, undo(people)))
	require.NoError(t, s.Apply(ctx, people))
	blocked, err := s.Blocked(ctx, []string{tag.ID, people.ID, places.ID})
	require.NoError(t, err)
	require.Equal(t, map[string]bool{tag.ID: true, places.ID: true}, blocked)

	people.Key, people.Op, people.Value = uuid.NewString(), "later", ""
	require.NoError(t, s.Apply(ctx, people))
	wrong = people
	wrong.Kind = ""
	require.ErrorIs(t, s.Apply(ctx, wrong), ErrConflict)
	require.ErrorIs(t, s.Apply(ctx, undo(wrong)), ErrConflict)
	require.NoError(t, s.Apply(ctx, undo(people)))
	people.Key, people.Op, people.Value = uuid.NewString(), "answer", "none"
	require.NoError(t, s.Apply(ctx, people))
	wrong = people
	wrong.Value = "unknown"
	require.ErrorIs(t, s.Apply(ctx, wrong), ErrConflict)
}
