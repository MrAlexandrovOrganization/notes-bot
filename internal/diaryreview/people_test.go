package diaryreview

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"notes-bot/internal/personcard"
)

type testVault struct {
	cards []personcard.Card
	dates []string
	fail  bool
}

func (v *testVault) PersonCards(context.Context) ([]personcard.Card, error) { return v.cards, nil }
func (v *testVault) CreatePersonCard(_ context.Context, name, date, id string) error {
	if v.fail {
		return errors.New("offline")
	}
	v.cards = append(v.cards, personcard.Card{Name: name, ID: id})
	v.dates = append(v.dates, date)
	return nil
}

func TestPersonIdentity(t *testing.T) {
	old := map[string]identity{
		"a": {ID: "a", Name: "Аня", Revision: "unique"},
		"b": {ID: "b", Name: "Боря", Revision: "same"},
		"c": {ID: "c", Name: "Вера", Revision: "same"},
		"d": {ID: "d", Name: "Даша"},
	}
	c := reconcile([]personcard.Card{
		{Name: "Анна", Revision: "unique", Aliases: []string{"Саша"}},
		{Name: "Борис", Revision: "same", Aliases: []string{"Саша"}},
		{Name: "Дарья", Aliases: []string{"Даша"}},
		{Name: "Копия", ID: "copy"}, {Name: "Вторая", ID: "copy"},
	}, old)
	require.Equal(t, "Анна", c.live["a"].Name)
	require.Equal(t, "Дарья", c.live["d"].Name)
	for _, n := range []string{"Саша", "Боря", "Вера", "Копия", "Вторая"} {
		id, occupied := c.find(n)
		require.True(t, occupied)
		require.Empty(t, id)
	}
	require.Empty(t, c.live["b"].ID)
	require.Empty(t, c.live["c"].ID)
}

func TestPersonBindings(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	v := &testVault{cards: []personcard.Card{{Name: "Анна", Revision: "unique"}}}
	_, err := s.pool.Exec(ctx, prepare+initial+daily)
	require.NoError(t, err)
	a := sample()
	a.Kind, a.Value = KindPeople, `["Анна","Нет карточки"]`
	args := a.args()
	_, err = s.pool.Exec(ctx, apply, append(args, nil)...)
	require.NoError(t, err)
	require.NoError(t, s.Migrate(ctx))
	sync := func(photos []PersonLink, create bool) People {
		t.Helper()
		p, err := s.SyncPeople(ctx, v, photos, create)
		require.NoError(t, err)
		return p
	}
	sync(nil, true)
	require.Empty(t, v.dates)
	v.cards[0].Name = "Анна А"
	p := sync(nil, false)
	require.Equal(t, []string{"Анна А", "Нет карточки"}, p.Display(a.Key, []string{"Анна", "Нет карточки"}))
	b := sample()
	b.Kind, b.Value = KindPeople, `["Анна А","Нет карточки","Ира","../test"]`
	require.NoError(t, s.EditDay(ctx, b, a.Key))
	sync(nil, false)
	require.Empty(t, v.dates)
	v.fail = true
	require.True(t, sync(nil, true).Pending)
	v.fail = false
	require.False(t, sync(nil, true).Pending)
	require.Equal(t, []string{b.Date}, v.dates)
	require.Equal(t, "Ира", v.cards[1].Name)
	require.NotEmpty(t, v.cards[1].ID)
	another := sample()
	another.Date, another.Kind, another.Value = "01-Mar-2024", KindPeople, `["Ира"]`
	require.NoError(t, s.Apply(ctx, another))
	photo := PersonLink{Key: uuid.NewString(), Name: "Ира"}
	sync([]PersonLink{photo}, true)
	v.cards[1].Name = "Ирина И"
	v.cards[1].Revision = "edited"
	s = New(s.pool)
	sync(nil, false)
	v.cards[1].Name = "Ирина Б"
	v.cards = append(v.cards, personcard.Card{Name: "Ира", ID: uuid.NewString()})
	p = sync([]PersonLink{photo}, true)
	require.Equal(t, []Rename{{photo, "Ирина Б"}}, p.Changes)
	require.Equal(t, []string{"Ирина Б"}, p.Display(another.Key, []string{"Ира"}))
	require.Equal(t, []string{"Анна А", "Нет карточки", "Ирина Б", "../test"}, p.Display(b.Key, []string{"Анна А", "Нет карточки", "Ира", "../test"}))
	require.Equal(t, "Ирина Б", p.Aliases["ирина и"])
	require.NotContains(t, p.Aliases, "ира")
	require.Len(t, v.dates, 1)
	require.NoError(t, s.EditDay(ctx, b, a.Key))
	require.NoError(t, s.Apply(ctx, undo(another)))
	conflict := sample()
	conflict.Kind, conflict.Value = KindPeople, `["Не создавать"]`
	require.ErrorIs(t, s.EditDay(ctx, conflict, a.Key), ErrConflict)
	sync(nil, true)
	require.Len(t, v.dates, 1)
	photo = PersonLink{Key: uuid.NewString(), Name: "Нина", Ordinal: 1}
	require.NoError(t, s.QueueGalleryPeople(ctx, photo.Key, 2))
	sync(nil, true)
	require.Len(t, v.dates, 1)
	sync([]PersonLink{photo}, true)
	require.Equal(t, []string{b.Date, ""}, v.dates)
	require.Equal(t, "Нина", v.cards[3].Name)
	require.NoError(t, s.QueueGalleryPeople(ctx, photo.Key, 2))
	sync([]PersonLink{photo}, true)
	require.Len(t, v.dates, 2)
}

func TestGalleryExplicitPersonIdentity(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	require.NoError(t, s.Migrate(ctx))
	id := uuid.NewString()
	v := &testVault{cards: []personcard.Card{{Name: "Аня", ID: id}}}
	d, err := s.SyncPeople(ctx, v, nil, false)
	require.NoError(t, err)
	require.Equal(t, id, d.IDs["Аня"])
	v.cards[0].Name = "Анна"
	v.cards = append(v.cards, personcard.Card{Name: "Аня", ID: uuid.NewString()})
	key := uuid.NewString()
	require.NoError(t, s.QueueGalleryPeople(ctx, key, 2))
	explicit := PersonLink{Key: key, Name: "Аня", PersonID: id}
	removed := PersonLink{Key: key, Ordinal: 1, Name: "Уже удалена", PersonID: uuid.NewString()}
	d, err = s.SyncPeople(ctx, v, []PersonLink{explicit, removed}, true)
	require.NoError(t, err)
	require.Equal(t, []Rename{{explicit, "Анна"}}, d.Changes)
	require.Empty(t, v.dates)
	require.Equal(t, id, d.IDs["Анна"])
}

func TestReadPersonDirectory(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	require.NoError(t, s.Migrate(ctx))
	v := &testVault{cards: []personcard.Card{{Name: "Аня", Revision: "legacy"}}}
	_, err := s.ReadPersonDirectory(ctx, v)
	require.ErrorIs(t, err, ErrConflict)
	list, err := s.pool.Query(ctx, peopleRead)
	require.NoError(t, err)
	require.False(t, list.Next())
	require.NoError(t, list.Err())
	list.Close()
	known, err := s.SyncPeople(ctx, v, nil, false)
	require.NoError(t, err)
	id := known.IDs["Аня"]
	require.True(t, validKey(id))
	embedded := uuid.NewString()
	v.cards = append(v.cards, personcard.Card{Name: "Вера", ID: embedded})
	directory, err := s.ReadPersonDirectory(ctx, v)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"Аня": id, "Вера": embedded}, directory.IDs)
	v.cards[0].Revision = "changed"
	directory, err = s.ReadPersonDirectory(ctx, v)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"Вера": embedded}, directory.IDs)
	v.cards[0].Name, v.cards[0].Revision = "Анна", "legacy"
	directory, err = s.ReadPersonDirectory(ctx, v)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"Вера": embedded}, directory.IDs)
	v.cards = []personcard.Card{{Name: "Вера", ID: embedded}, {Name: "Копия", ID: embedded}}
	_, err = s.ReadPersonDirectory(ctx, v)
	require.ErrorIs(t, err, ErrConflict)
	v.cards[1] = personcard.Card{Name: "Вера", ID: uuid.NewString()}
	directory, err = s.ReadPersonDirectory(ctx, v)
	require.NoError(t, err)
	require.Empty(t, directory.IDs["Вера"])
	require.Len(t, directory.Identities["Вера"], 2)
	require.Len(t, directory.Choices(true), 2)
	require.Empty(t, v.dates)
	v.cards = nil
	directory, err = s.ReadPersonDirectory(ctx, v)
	require.NoError(t, err)
	require.Empty(t, directory.IDs)
}

func TestNamesakeDirectory(t *testing.T) {
	const first = "00000000-0000-4000-8000-000000000001"
	const second = "00000000-0000-4000-8000-000000000002"
	duplicate := uuid.NewString()
	c := reconcile([]personcard.Card{
		{Name: "Женя", ID: second}, {Name: "Женя", ID: first},
		{Name: "Саша", ID: duplicate}, {Name: "Копия", ID: duplicate},
		{Name: "Маша"}, {Name: "МАША"},
	}, nil)
	for _, name := range []string{"Женя", "Саша", "Копия", "Маша", "МАША"} {
		id, occupied := c.find(name)
		require.True(t, occupied)
		require.Empty(t, id)
	}
	d := c.directory()
	require.Equal(t, []string{first, second}, d.Identities["Женя"])
	require.Len(t, d.Identities, 1)
	require.Empty(t, d.IDs["Женя"])
	require.Contains(t, d.Choices(true), PersonChoice{ID: first, Name: "Женя"})
	require.Contains(t, d.Choices(true), PersonChoice{ID: second, Name: "Женя"})
	require.Contains(t, d.Choices(false), PersonChoice{Name: "Женя"})
}

func TestGalleryNamesakeBinding(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	require.NoError(t, s.Migrate(ctx))
	first, second := uuid.NewString(), uuid.NewString()
	v := &testVault{cards: []personcard.Card{{Name: "Женя", ID: first}, {Name: "Женя", ID: second}}}
	chosen := PersonLink{Key: uuid.NewString(), Name: "Женя", PersonID: second}
	ambiguous := PersonLink{Key: uuid.NewString(), Name: "Женя"}
	photos := []PersonLink{chosen, ambiguous}
	for _, link := range photos {
		require.NoError(t, s.QueueGalleryPeople(ctx, link.Key, 1))
	}
	d, err := s.SyncPeople(ctx, v, photos, true)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{first, second}, d.Identities["Женя"])
	require.Empty(t, d.Changes)
	v.cards[0].Name, v.cards[1].Name = "Евгений", "Евгения"
	d, err = New(s.pool).SyncPeople(ctx, v, photos, true)
	require.NoError(t, err)
	require.Equal(t, []Rename{{chosen, "Евгения"}}, d.Changes)
	require.Empty(t, v.dates)
}
