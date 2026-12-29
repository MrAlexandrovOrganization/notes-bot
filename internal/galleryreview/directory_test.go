package galleryreview

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"notes-bot/internal/diaryreview"
)

func TestPublishDirectoryContract(t *testing.T) {
	token := strings.Repeat("x", 48)
	body := make(chan string, 1)
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.RequestURI() != "/api/notes/people/directory" ||
			r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("Content-Type") != "application/json" ||
			r.Host != "gallery.test" {
			t.Error("invalid directory request")
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		body <- string(raw)
		_, _ = io.WriteString(w, `{"stored":true}`)
	}))
	defer service.Close()
	client, err := New(strings.TrimPrefix(service.URL, "http://"), "gallery.test", token)
	require.NoError(t, err)

	id, duplicate := uuid.NewString(), uuid.NewString()
	name := strings.Repeat("Я", 48)
	first, second, third := uuid.NewString(), uuid.NewString(), uuid.NewString()
	directory := diaryreview.People{
		Names: []string{name, name + "А", "Без ID", "Нуль", "Копия", "Повтор", "Тёзка", "тёзка", "Ошибка", "Иной формат"},
		IDs: map[string]string{
			name: id, name + "А": uuid.NewString(), "Нуль": uuid.Nil.String(),
			"Копия": duplicate, "Повтор": duplicate,
			"Ошибка": "invalid", "Иной формат": "AAAAAAAA-AAAA-AAAA-AAAA-AAAAAAAAAAAA",
			"Удалён": uuid.NewString(),
		},
		Identities: map[string][]string{"Тёзка": {first, second, first}, "тёзка": {third}},
		Aliases:    map[string]string{"псевдоним": name},
		Changes:    []diaryreview.Rename{{To: "История"}},
	}
	require.NoError(t, client.PublishDirectory(t.Context(), directory))
	require.JSONEq(t, `{"people":[{"id":"`+id+`","name":"`+name+`"},
		{"id":"`+first+`","name":"Тёзка"},{"id":"`+second+`","name":"Тёзка"},
		{"id":"`+third+`","name":"тёзка"}]}`, <-body)
	require.NoError(t, client.PublishDirectory(t.Context(), diaryreview.People{}))
	require.JSONEq(t, `{"people":[]}`, <-body)
}

func TestPublishDirectoryResponses(t *testing.T) {
	for _, tc := range []struct {
		status int
		reply  string
		want   error
	}{
		{404, "old server", nil},
		{401, "private", ErrUnavailable},
		{500, "private", ErrUnavailable},
		{200, `{"stored":false}`, ErrUnavailable},
		{200, `{}`, ErrUnavailable},
		{200, "private", ErrUnavailable},
	} {
		service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, tc.reply)
		}))
		client, err := New(strings.TrimPrefix(service.URL, "http://"), "gallery.test", strings.Repeat("x", 48))
		require.NoError(t, err)
		err = client.PublishDirectory(t.Context(), diaryreview.People{})
		service.Close()
		require.ErrorIs(t, err, tc.want)
	}
}

func TestPublishCreatedPersonRequiresCanonicalDirectory(t *testing.T) {
	id := uuid.NewString()
	const name = "Пример"
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("must not publish a missing, mismatched or ambiguous card")
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer service.Close()
	client, err := New(strings.TrimPrefix(service.URL, "http://"), "gallery.test", strings.Repeat("x", 48))
	require.NoError(t, err)
	for _, directory := range []diaryreview.People{
		{},
		{Names: []string{name}, IDs: map[string]string{name: uuid.NewString()}},
		{Names: []string{"Другой"}, IDs: map[string]string{"Другой": id}, Aliases: map[string]string{name: "Другой"}},
		{Names: []string{name, "Другой"}, IDs: map[string]string{name: id, "Другой": id}},
	} {
		require.ErrorIs(t, client.PublishCreatedPerson(t.Context(), directory, id, name), ErrConflict)
	}
}
