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
	directory := diaryreview.People{
		Names: []string{name, name + "А", "Без ID", "Нуль", "Копия", "Повтор", "Тёзка", "тёзка", "Ошибка", "Иной формат"},
		IDs: map[string]string{
			name: id, name + "А": uuid.NewString(), "Нуль": uuid.Nil.String(),
			"Копия": duplicate, "Повтор": duplicate, "Тёзка": uuid.NewString(), "тёзка": uuid.NewString(),
			"Ошибка": "invalid", "Иной формат": "AAAAAAAA-AAAA-AAAA-AAAA-AAAAAAAAAAAA",
			"Удалён": uuid.NewString(),
		},
		Aliases: map[string]string{"псевдоним": name},
		Changes: []diaryreview.Rename{{To: "История"}},
	}
	require.NoError(t, client.PublishDirectory(t.Context(), directory))
	require.JSONEq(t, `{"people":[{"id":"`+id+`","name":"`+name+`"}]}`, <-body)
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
