package webapp

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"notes-bot/core"
	"notes-bot/frontends/telegram/clients"
	"notes-bot/internal/diarymeta"
	"notes-bot/internal/diaryreview"
	"notes-bot/internal/galleryreview"
	pb "notes-bot/proto/notes"
)

// Use a disposable vault, a real Core over gRPC and a private database schema.
// This runs in its own test process because Core reads its vault path once.
func TestMobilePersonRoundTrip(t *testing.T) {
	dsn := os.Getenv("TEST_DIARY_REVIEW_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated local PostgreSQL")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	require.True(t, net.ParseIP(cfg.ConnConfig.Host).IsLoopback() || cfg.ConnConfig.Host == "localhost" || filepath.IsAbs(cfg.ConnConfig.Host))
	require.Empty(t, cfg.ConnConfig.Fallbacks)
	admin, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	defer admin.Close()
	schema := pgx.Identifier{"people_" + strings.ReplaceAll(uuid.NewString(), "-", "")}.Sanitize()
	_, err = admin.Exec(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	defer func() {
		_, e := admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		require.NoError(t, e)
	}()
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	defer pool.Close()
	store := diaryreview.New(pool)
	require.NoError(t, store.Migrate(ctx))
	vault := t.TempDir()
	t.Setenv("NOTES_DIR", vault)
	t.Setenv("TEMPLATE_SUBDIR", "Templates")
	for _, dir := range []string{"Templates", "Daily", "Tags/People"} {
		require.NoError(t, os.MkdirAll(filepath.Join(vault, dir), 0755))
	}
	const body = "---\ntags: []\n---\n---\nВстреча с Ирой вечером."
	for _, file := range []string{"Templates/Daily.md", "Daily/01-Jan-2024.md", "Daily/02-Jan-2024.md"} {
		require.NoError(t, os.WriteFile(filepath.Join(vault, file), []byte(body), 0644))
	}
	rpc := grpc.NewServer()
	pb.RegisterNotesServiceServer(rpc, core.NewDefaultNotesServer())
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = rpc.Serve(listener) }()
	defer rpc.Stop()
	host, port, err := net.SplitHostPort(listener.Addr().String())
	require.NoError(t, err)
	client, err := clients.NewCoreClient(host, port)
	require.NoError(t, err)
	defer client.Close()
	a := testApp(t)
	a.Core, a.Review = client, store
	router := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	const path = "/mobile/v1/review/"
	get := func(date string) dayReview {
		t.Helper()
		res := mobileRequest(router, "GET", path+"day?date="+date, token, "")
		require.Equal(t, 200, res.Code)
		var day dayReview
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &day))
		return day
	}
	post := func(route string, payload any, code int) {
		t.Helper()
		data, e := json.Marshal(payload)
		require.NoError(t, e)
		require.Equal(t, code, mobileRequest(router, "POST", path+route, token, string(data)).Code)
	}
	d1, d2 := get("01-Jan-2024"), get("02-Jan-2024")
	edit := editDayRequest{Key: uuid.NewString(), Date: d1.Date, Revision: d1.Revision, Kind: "people", Value: new(`["Ира"]`)}
	post("day", edit, 200)
	beforeRename, _, err := client.ReadDiaryMarkdown(ctx, d1.Date)
	require.NoError(t, err)
	initial, err := diarymeta.Read(beforeRename)
	require.NoError(t, err)
	require.Equal(t, []string{"Ира"}, initial.People.Values)
	require.Len(t, initial.People.IDs, 1)
	require.NotEmpty(t, initial.People.IDs[0])
	require.Contains(t, beforeRename, "[[Tags/People/Ира]]")
	original := filepath.Join(vault, "Tags/People/Ира.md")
	data, err := os.ReadFile(original)
	require.NoError(t, err)
	require.Contains(t, string(data), "notes_person_id:")
	require.Contains(t, string(data), "[[01-Jan-2024]]")
	require.Contains(t, string(data), "## Взаимодействия")
	review := diaryreview.Action{Key: uuid.NewString(), Date: d2.Date, Kind: "people", Revision: d2.Revision, ID: dailyCardID("people", d2.Date, d2.Revision), Op: "answer", Value: `["Ира","Петя"]`}
	post("action", review, 200)
	require.FileExists(t, filepath.Join(vault, "Tags/People/Петя.md"))
	key := uuid.NewString()
	var change map[string]any
	gallery := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/notes/action":
			_, _ = w.Write([]byte(`{"stored":true}`))
		case "/api/notes/people/links":
			_ = json.NewEncoder(w).Encode(map[string]any{"links": []diaryreview.PersonLink{{Key: key, Name: "Ира"}, {Key: key, Name: "Света", Ordinal: 1}}})
		case "/api/notes/people/rename":
			if err := json.NewDecoder(r.Body).Decode(&change); err != nil {
				t.Error(err)
			}
			_, _ = w.Write([]byte(`{"renamed":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer gallery.Close()
	a.Gallery, err = galleryreview.New(strings.TrimPrefix(gallery.URL, "http://"), "gallery.test", strings.Repeat("x", 48))
	require.NoError(t, err)
	post("gallery/action", galleryreview.Action{Key: key, Kind: "people", ID: strings.Repeat("b", 64), Revision: strings.Repeat("c", 64), Op: "answer", Value: `["Ира","Света"]`}, 200)
	require.FileExists(t, filepath.Join(vault, "Tags/People/Света.md"))
	updated := filepath.Join(vault, "Tags/People/Ирина Б.md")
	require.NoError(t, os.Rename(original, updated))
	require.NoError(t, os.WriteFile(updated, append(data, []byte("\nНовый факт")...), 0644))
	a.syncGalleryPeople(ctx)
	a.syncMetadata(ctx, "")
	require.Equal(t, map[string]any{"key": key, "ordinal": float64(0), "from": "Ира", "to": "Ирина Б"}, change)
	post("day", edit, 200)
	post("action", review, 200)
	require.NoFileExists(t, original)
	require.Equal(t, []string{"Ирина Б"}, get(d1.Date).People.Values)
	require.Equal(t, []string{"Ирина Б", "Петя"}, get(d2.Date).People.Values)
	require.Contains(t, get(d1.Date).People.Options, "Ирина Б")
	archive := mobileRequest(router, "GET", path+"progress?review=1", token, "")
	require.Equal(t, 200, archive.Code)
	var page reviewProgressPage
	require.NoError(t, json.Unmarshal(archive.Body.Bytes(), &page))
	require.Len(t, page.Reviews, 2)
	require.Equal(t, []string{"Ирина Б", "Петя"}, page.Reviews[0].People.Values)
	require.Equal(t, []string{"Ирина Б"}, page.Reviews[1].People.Values)
	edit.Key, edit.Value = uuid.NewString(), new(`["Конфликт"]`)
	post("day", edit, 409)
	require.NoFileExists(t, filepath.Join(vault, "Tags/People/Конфликт.md"))
	got, err := os.ReadFile(filepath.Join(vault, "Daily/01-Jan-2024.md"))
	require.NoError(t, err)
	marks, err := diarymeta.Read(string(got))
	require.NoError(t, err)
	require.Equal(t, initial.People.IDs, marks.People.IDs)
	require.Equal(t, []string{"Ирина Б"}, marks.People.Values)
	require.Contains(t, string(got), "[[Tags/People/Ирина Б]]")
	unchanged, err := diarymeta.Write(string(got), diarymeta.Day{})
	require.NoError(t, err)
	require.Equal(t, body, unchanged)
	require.Equal(t, d1.Revision, get(d1.Date).Revision)
}

type directoryStore struct {
	diaryReviewStore
	peopleStore
	directory diaryreview.People
	err       error
}

func (s directoryStore) SyncPeople(context.Context, diaryreview.PersonVault, []diaryreview.PersonLink, bool) (diaryreview.People, error) {
	return diaryreview.People{}, context.DeadlineExceeded
}

func (s directoryStore) ReadPersonDirectory(ctx context.Context, _ diaryreview.PersonVault) (diaryreview.People, error) {
	if _, ok := ctx.Deadline(); !ok {
		return diaryreview.People{}, context.Canceled
	}
	return s.directory, s.err
}

type directoryCore struct {
	clients.CoreService
	diaryreview.PersonVault
}

func TestGalleryDirectoryAfterSyncFailure(t *testing.T) {
	a := testApp(t)
	id := uuid.NewString()
	store := directoryStore{directory: diaryreview.People{Names: []string{"Анна"}, IDs: map[string]string{"Анна": id}}}
	a.Core, a.Review = directoryCore{}, store
	published := make(chan map[string][]map[string]string, 2)
	gallery := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/notes/people/links":
			_, _ = w.Write([]byte(`{"links":[]}`))
		case "/api/notes/people/directory":
			var body map[string][]map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			published <- body
			_, _ = w.Write([]byte(`{"stored":true}`))
		default:
			t.Error("unexpected request")
			http.NotFound(w, r)
		}
	}))
	defer gallery.Close()
	var err error
	a.Gallery, err = galleryreview.New(strings.TrimPrefix(gallery.URL, "http://"), "gallery.test", strings.Repeat("x", 48))
	require.NoError(t, err)
	cycle, cancel := context.WithCancel(t.Context())
	directory, ok := a.syncGalleryPeople(cycle)
	cancel()
	require.False(t, ok)
	a.publishGalleryDirectory(t.Context(), directory, ok)
	require.Len(t, published, 1)
	require.Equal(t, []map[string]string{{"id": id, "name": "Анна"}}, (<-published)["people"])
	store.err = context.DeadlineExceeded
	a.Review = store
	a.publishGalleryDirectory(t.Context(), directory, false)
	require.Empty(t, published)
}
