package diarymeta

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

const (
	key    = "11111111-1111-4111-8111-111111111111"
	person = "22222222-2222-4222-8222-222222222222"
	other  = "33333333-3333-4333-8333-333333333333"
)

func sample() Day {
	return Day{
		People: Field{Key: key, State: "selected", Values: []string{"Маша Б", "Саша", "Не/файл"}, IDs: []string{person, "", other}},
		Places: Field{Key: other, State: "selected", Values: []string{`Кафе "Лён": #1`, "А---Б", "Парк & <озеро>"}, IDs: []string{"", "", ""}},
	}
}

func TestRoundTrip(t *testing.T) {
	const prefix = "---\ndate: \"[[14-Jun-2024]]\"\ntags:\n  - \"#день\"\nОценка: 7\ntitle: 'День'  # оставить\ncustom:\n  notes_people: чужое\n# Конец\n"
	const suffix = "---\n- [ ] Задача\n---\n\nТекст\nnotes_people: []\n---\n<!-- notes-bot:append:receipt -->"
	for _, nl := range []string{"\n", "\r\n"} {
		before := strings.ReplaceAll(prefix+suffix, "\n", nl)
		d, err := Read(before)
		require.NoError(t, err)
		require.Equal(t, Day{}, d)
		out, err := Write(before, sample())
		require.NoError(t, err)
		require.True(t, strings.HasPrefix(out, strings.ReplaceAll(prefix, "\n", nl)))
		require.True(t, strings.HasSuffix(out, strings.ReplaceAll(suffix, "\n", nl)))
		require.NotContains(t, strings.ReplaceAll(out, nl, ""), "\n")
		require.Equal(t, strings.Count(before, "---"), strings.Count(out, "---"))
		var props map[string]any
		require.NoError(t, yaml.Unmarshal([]byte(strings.Split(out, "---")[1]), &props))
		require.Equal(t, []any{"[[Tags/People/Маша Б]]", "Саша", "Не/файл"}, props["notes_people"])
		require.Equal(t, []any{person, "", other}, props["notes_people_ids"])
		require.Equal(t, "selected", props["notes_places_state"])
		require.Equal(t, other, props["notes_places_key"])
		got, err := Read(out)
		require.NoError(t, err)
		require.Equal(t, sample(), got)
		repeated, err := Write(out, got)
		require.NoError(t, err)
		require.Equal(t, out, repeated)

		got.People.Values[0] = "Мария Б"
		edited, err := Write(strings.Replace(out, "---"+nl+"- [ ]", "rating_extra: keep"+nl+"---"+nl+"- [ ]", 1), got)
		require.NoError(t, err)
		require.Contains(t, edited, "[[Tags/People/Мария Б]]")
		require.NotContains(t, edited, "Маша Б")
		require.Contains(t, edited, "rating_extra: keep"+nl)
		restored, err := Write(out, Day{})
		require.NoError(t, err)
		require.Equal(t, before, restored)
	}
}

func TestStates(t *testing.T) {
	for _, source := range []string{"---\n---\n---", "---\n# comment\n---", "---\nОценка:\n---\n---\n"} {
		for _, state := range []string{"none", "unknown", "later", "removed"} {
			want := Day{Places: Field{Key: key, State: state}}
			out, err := Write(source, want)
			require.NoError(t, err)
			require.NotContains(t, out, "notes_people")
			got, err := Read(out)
			require.NoError(t, err)
			require.Equal(t, want, got)
			reset, err := Write(out, Day{})
			require.NoError(t, err)
			require.Equal(t, source, reset)
		}
	}
}

func TestDoNotOverwriteAmbiguousMetadata(t *testing.T) {
	good, err := Write("---\ntitle: OK\n---\n---\n", sample())
	require.NoError(t, err)
	for _, content := range []string{
		"", "title: x\n---\n---\n", "---\ntitle: x\n", "---\ntitle: [\n---\n---\n",
		"---\ntitle: x\ntitle: y\n---\n", "---\ntitle: A---B\n---\n", "---\nx: 1\n...\n---\n",
		"---\nnotes_people: []\n---\n", "---\n'notes_people': []\n---\n",
		strings.Replace(good, "title: OK", "notes_people: []", 1),
		strings.Replace(good, key, "broken", 1),
		strings.Replace(good, "selected", "none", 1),
		strings.Replace(good, "selected", "selected # human comment", 1),
		strings.Replace(good, `["`+person+`","","`+other+`"]`, "[]", 1),
		strings.Replace(good, "[[Tags/People/Маша Б]]", "Маша Б", 1),
	} {
		_, err := Read(content)
		require.Error(t, err, content)
		_, err = Write(content, Day{})
		require.Error(t, err, content)
	}
}

func TestRejectInvalidSelection(t *testing.T) {
	for _, item := range []Field{
		{State: "none"}, {Key: key}, {Key: key, State: "deleted"}, {Key: key, State: "selected"},
		{Key: key, State: "none", Values: []string{"Лена"}},
		{Key: key, State: "selected", Values: []string{"Лена"}},
		{Key: key, State: "selected", Values: []string{"Лена"}, IDs: []string{"bad"}},
		{Key: key, State: "selected", Values: []string{"Лена", "лена"}, IDs: []string{"", ""}},
		{Key: key, State: "selected", Values: []string{"Лена\nnotes_places: []"}, IDs: []string{""}},
		{Key: key, State: "selected", Values: []string{string([]byte{0xff})}, IDs: []string{""}},
	} {
		_, err := Write("---\ntags: []\n---\n---\n", Day{People: item})
		require.Error(t, err)
	}
}

func TestBlockListsAndFormatting(t *testing.T) {
	const prefix = "---\ntags:\n  - daily\n"
	const middle = "# Не менять\ncustom:  x\n"
	const suffix = "title: Фотографии\n---\n---\nТекст"
	body := prefix + "notes_people:\n  - \"[[Tags/People/Аня]]\"\n  - Коля\n" + middle +
		"notes_people_ids:\n  - " + person + "\n  - ''\nnotes_people_key: " + key + "\nnotes_people_state: selected\n" + suffix
	want := Day{People: Field{Key: key, State: "selected", Values: []string{"Аня", "Коля"}, IDs: []string{person, ""}}}
	got, err := Read(body)
	require.NoError(t, err)
	require.Equal(t, want, got)
	out, err := Write(body, want)
	require.NoError(t, err)
	require.Equal(t, body, out)
	want.People.Values[0] = "Анна"
	edited, err := Write(body, want)
	require.NoError(t, err)
	got, err = Read(edited)
	require.NoError(t, err)
	require.Equal(t, want, got)
	cleared, err := Write(edited, Day{})
	require.NoError(t, err)
	require.Equal(t, prefix+middle+suffix, cleared)

	for _, invalid := range []string{
		strings.Replace(body, "  - Коля", "  - Коля # примечание", 1),
		strings.Replace(body, "notes_people:", "notes_people: # keep", 1),
		strings.Replace(body, key, key+"\n  extra", 1),
		strings.Replace(body, "  - Коля", "  - Коля\n    другой", 1),
		strings.Replace(body, "  - Коля", "  - null", 1),
	} {
		_, err = Write(invalid, Day{})
		require.Error(t, err)
	}
}

func TestUnsafeNestedOrReservedProperty(t *testing.T) {
	good, err := Write("---\ntitle: OK\n---\n", sample())
	require.NoError(t, err)
	for _, content := range []string{
		strings.Replace(good, "title: OK", "custom:\n  desc: a\n  desc: b", 1),
		strings.Replace(good, "selected", "selected\n  continued", 1),
		strings.Replace(good, "selected", "&record selected", 1),
	} {
		_, err = Write(content, Day{})
		require.Error(t, err)
	}
	for _, s := range []string{"Контроль\ufffe", "Контроль\uffff"} {
		bad := sample()
		bad.Places.Values[0] = s
		_, err := Write(good, bad)
		require.Error(t, err)
	}
}
