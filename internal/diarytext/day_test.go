package diarytext

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

func TestNamesSuggestBothCardsWithoutSelecting(t *testing.T) {
	idx := IndexPeople([]string{"Ирина Орлова", "Ирина Соколова", "Егор Петров", "Серёжа Фомин", "Андрей Никольский", "Мария Лесная", "  ", "Неверное\nимя"})
	text := "С Ириной не виделись, только вспоминал Ирину. Позвонил Егору, Андрею."
	got := idx.People(text)
	require.Equal(t, []string{"Ирина Орлова", "Ирина Соколова", "Егор Петров", "Андрей Никольский"}, got.Values)
	require.True(t, strings.HasPrefix(text[got.Focus:], "Ириной"))
	require.Equal(t, []string{"Серёжа Фомин", "Мария Лесная"}, idx.People("Сережей и Марией").Values)
	require.Empty(t, idx.People("Подписано Егоровым").Values)
}

func TestPlaceHintsAndExcerpt(t *testing.T) {
	idx := IndexPeople([]string{"Ирина Орлова"})
	text := "На работе, потом в зал. У Ирины был план зайти в кафе «Два кота».\nДомой через Новый Арбат."
	require.Equal(t, []string{"Работа", "Спортзал", "Дом", "Два кота", "Новый Арбат"}, idx.Places(text).Values)
	require.Empty(t, idx.Places("В комнате, в кафе «   »").Values)
	long := strings.Repeat("💡", 900) + " в город Лесной " + strings.Repeat("э", 1000)
	excerpt := Excerpt(long, idx.Places(long).Focus)
	require.True(t, utf8.ValidString(excerpt))
	require.Contains(t, long, excerpt)
	require.Contains(t, excerpt, "Лесной")
	require.LessOrEqual(t, utf8.RuneCountInString(excerpt), 650)
	require.Equal(t, "одна строка", Excerpt(" \n одна строка \n", 0))
}
