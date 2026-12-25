package core

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/emptypb"

	pb "notes-bot/proto/notes"
)

func TestPersonCardRoundTrip(t *testing.T) {
	vault := setupRealConfig(t)
	ctx := t.Context()
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	pb.RegisterNotesServiceServer(server, NewDefaultNotesServer())
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///test", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	c := pb.NewNotesServiceClient(conn)
	list := func() []*pb.PersonCard {
		out, err := c.ListPersonCards(ctx, &emptypb.Empty{})
		require.NoError(t, err)
		return out.Cards
	}
	require.Empty(t, list())
	const template = "---\r\ndate: \"[[{{date}}]]\"\r\ntitle:\r\ntags:\r\n  - \"#people\"\r\nbirth:\r\nextra: keep\r\n---\r\n## Факты\r\n\r\n## Наблюдения\r\n\r\n---\r\n"
	require.NoError(t, os.WriteFile(filepath.Join(vault, "Templates/People.md"), []byte(template), 0644))
	req := &pb.CreatePersonCardRequest{Name: "Ирина А", Date: "09-May-2025", Id: uuid.NewString()}
	_, err = c.CreatePersonCard(ctx, req)
	require.NoError(t, err)
	oldPath := filepath.Join(vault, "Tags/People/Ирина А.md")
	b, err := os.ReadFile(oldPath)
	require.NoError(t, err)
	require.Equal(t, "---\nnotes_person_id: "+req.Id+"\ndate: \"[[09-May-2025]]\"\ntitle:\ntags:\n  - \"#people\"\nbirth:\nextra: keep\n---\n## Факты\n\n## Наблюдения\n\n## Взаимодействия\n\n---\n", string(b))
	cards := list()
	require.Len(t, cards, 1)
	require.Equal(t, req.Id, cards[0].Id)
	require.Empty(t, cards[0].Revision)
	edited := []byte(strings.Replace(string(b), "title:", "aliases: [Ирина А, Ира]\ntitle:", 1) + "Старая запись\n")
	require.NoError(t, os.WriteFile(oldPath, edited, 0644))
	_, err = c.CreatePersonCard(ctx, req)
	require.NoError(t, err)
	require.NoError(t, os.Rename(oldPath, filepath.Join(vault, "Tags/People/Ирина В.md")))
	cards = list()
	require.Len(t, cards, 1)
	require.Equal(t, "Ирина В", cards[0].Name)
	require.Equal(t, req.Id, cards[0].Id)
	require.Equal(t, taskContentHash(edited), cards[0].Revision)
	require.Equal(t, []string{"Ирина А", "Ира"}, cards[0].Aliases)
	_, err = c.CreatePersonCard(ctx, req)
	require.Equal(t, codes.AlreadyExists, status.Code(err))
	require.NoFileExists(t, oldPath)
}

func TestPersonCardsLegacyAndUnsafePaths(t *testing.T) {
	vault := setupRealConfig(t)
	ctx := t.Context()
	s := &NotesServer{}
	dir := filepath.Join(vault, "Tags/People")
	require.NoError(t, os.MkdirAll(dir, 0755))
	legacy := []byte("---\naliases: Лиза\n---\nАвторский текст\n")
	path := filepath.Join(dir, "Елизавета.md")
	require.NoError(t, os.WriteFile(path, legacy, 0644))
	require.NoError(t, os.Symlink(path, filepath.Join(dir, "Ссылка.md")))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".скрыто.md"), nil, 0644))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "Папка.md"), 0755))
	list, err := s.ListPersonCards(ctx, nil)
	require.NoError(t, err)
	require.Len(t, list.Cards, 1)
	require.Empty(t, list.Cards[0].Id)
	require.Equal(t, []string{"Лиза"}, list.Cards[0].Aliases)
	for _, name := range []string{"Елизавета", "ЕЛИЗАВЕТА", "Лиза", "Ссылка", "Папка"} {
		_, err = s.CreatePersonCard(ctx, &pb.CreatePersonCardRequest{Name: name, Id: uuid.NewString()})
		require.Error(t, err)
	}
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, legacy, b)
	for _, name := range []string{"", ".hidden", "a.md", "../escape", "Обман/файл", "Тест\nАбв", "Путь\\файл", "Тест#заголовок", " Лиза", "Лиза ", strings.Repeat("я", 121)} {
		_, err = s.CreatePersonCard(ctx, &pb.CreatePersonCardRequest{Name: name, Id: uuid.NewString()})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
	for _, req := range []*pb.CreatePersonCardRequest{{Name: "Имя", Id: "not-id"}, {Name: "Имя", Id: uuid.NewString(), Date: "31-Feb-2010"}} {
		_, err = s.CreatePersonCard(ctx, req)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
	require.NoError(t, os.Rename(dir, dir+"-old"))
	require.NoError(t, os.Symlink("People-old", dir))
	_, err = s.CreatePersonCard(ctx, &pb.CreatePersonCardRequest{Name: "Имя", Id: uuid.NewString()})
	require.Error(t, err)
	require.NoFileExists(t, filepath.Join(dir, "Имя.md"))
}

func TestPersonCardConcurrentCreate(t *testing.T) {
	vault := setupRealConfig(t)
	s := &NotesServer{}
	ctx := t.Context()
	names := []string{"Лена", "ЛЕНА", "Лена"}
	results := make(chan codes.Code, len(names))
	for _, name := range names {
		go func() {
			_, err := s.CreatePersonCard(ctx, &pb.CreatePersonCardRequest{Name: name, Id: uuid.NewString()})
			results <- status.Code(err)
		}()
	}
	require.ElementsMatch(t, []codes.Code{codes.OK, codes.AlreadyExists, codes.AlreadyExists}, []codes.Code{<-results, <-results, <-results})
	list, err := s.ListPersonCards(ctx, nil)
	require.NoError(t, err)
	require.Len(t, list.Cards, 1)
	card := list.Cards[0]
	body, err := os.ReadFile(filepath.Join(vault, "Tags/People", card.Name+".md"))
	require.NoError(t, err)
	require.NotContains(t, string(body), "[[")
	require.NotContains(t, string(body), "{{")
	require.Equal(t, 1, strings.Count(string(body), "## Взаимодействия"))
	require.Contains(t, string(body), "#people")
	require.NotEmpty(t, card.Id)
}

func TestPersonCardLegacyIdentity(t *testing.T) {
	for _, body := range []string{"", "   ", "---\ndate: \"[[07-Apr-2026]]\"\ntitle:\nbirth:\n---\n## Факты\n- \n## Наблюдения\n---"} {
		require.Empty(t, personMetadata("Ира", []byte(body)).Revision)
	}
	for _, body := range []string{"---\ntitle: Ира\n---\n## Факты\n", "---\nbirth: 2000-12-01\n---\n", "## Факты\n- Текст"} {
		require.Equal(t, taskContentHash([]byte(body)), personMetadata("Ира", []byte(body)).Revision)
	}
}

func TestPersonCardUnsafeTemplateAndPublication(t *testing.T) {
	vault := setupRealConfig(t)
	s := &NotesServer{}
	req := &pb.CreatePersonCardRequest{Name: "Лена", Id: uuid.NewString()}
	require.NoError(t, os.Symlink("Daily.md", filepath.Join(vault, "Templates/People.md")))
	_, err := s.CreatePersonCard(t.Context(), req)
	require.Error(t, err)
	folder := filepath.Join(vault, "Tags/People")
	dest := filepath.Join(folder, "Лена.md")
	require.NoFileExists(t, dest)
	dir, err := os.OpenRoot(folder)
	require.NoError(t, err)
	defer dir.Close()
	require.NoError(t, os.WriteFile(dest, []byte("original"), 0644))
	require.Equal(t, codes.AlreadyExists, status.Code(publishPersonCard(dir, "Лена.md", "new")))
	raw, err := os.ReadFile(dest)
	require.NoError(t, err)
	require.Equal(t, "original", string(raw))
}
