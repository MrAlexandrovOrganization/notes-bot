package search

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"notes-bot/internal/taskidentity"
	pb "notes-bot/proto/search"
)

func TestCompletedTasksByDay(t *testing.T) {
	content := "---\nmetadata: |\n  - [x] hidden [completion:: 2026-12-10]\n---\n" +
		"- [x] Grocery list [completion:: 2026-12-11]\n" +
		"\t1. [X] Nested order [completion:: 2026-12-11] #shopping\n" +
		"\t2. [x] Other day [completion:: 2026-12-12]\n" +
		"- [ ] Pending [completion:: 2026-12-11]\n" +
		"- [x] Undated\n" +
		"- [x] Impossible dates [completion:: 2026-02-29] [completion:: 0000-01-01]\n" +
		"- [x] Field example `[completion:: 2026-12-11]`\n" +
		"- [x] Hidden field <!-- [completion:: 2026-12-11] -->\n\n" +
		"<!--\n- [x] Comment [completion:: 2026-12-11]\n-->\n\n" +
		"```markdown\n- [x] Code example [completion:: 2026-12-11]\n```\n"
	require.Equal(t, map[string]int{"2026-12-11": 2, "2026-12-12": 1}, completedTasksByDay(content))
}

func TestCompletedTaskIndex(t *testing.T) {
	dsn := os.Getenv("TEST_SEARCH_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated search database")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	defer pool.Close()
	require.NoError(t, EnsureSchema(ctx, pool, FeatureConfig{}, 1024))
	_, err = pool.Exec(ctx, "TRUNCATE notes CASCADE")
	require.NoError(t, err)

	vault := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(vault, "Daily"), 0o700))
	write := func(name, content string) {
		t.Helper()
		require.NoError(t, os.WriteFile(filepath.Join(vault, name), []byte(content), 0o600))
	}
	write("Daily/01-Dec-2026.md", "---\nОценка: 7\n---\n- [x] Daily [completion:: 2026-12-11]\n---\nТекст\n")
	write("Shopping.md", "1. [x] Purchase [completion:: 2026-12-11]\n")
	write("Undated.md", "- [x] Existing without date\n")

	indexer := NewIndexer(&Config{NotesDir: vault}, pool, nil, nil, nil)
	sync := func() SyncStats {
		t.Helper()
		stats, err := indexer.SyncOnce(ctx)
		require.NoError(t, err)
		require.Zero(t, stats.Errors)
		return stats
	}
	assertCount := func(day string, want int64) {
		t.Helper()
		var count int64
		err := pool.QueryRow(ctx, "SELECT COALESCE(sum(completed), 0) FROM completed_tasks_by_day WHERE day = $1::text::date", day).Scan(&count)
		require.NoError(t, err)
		require.Equal(t, want, count, day)
	}
	require.Equal(t, 3, sync().Added)
	assertCount("2026-12-01", 0)
	assertCount("2026-12-11", 2)

	server := &SearchServer{pool: pool}
	history := func() []string {
		t.Helper()
		res, err := server.CompletedTasks(ctx, &pb.CompletedTasksRequest{DateFrom: "2026-12-11", DateUntil: "2026-12-12"})
		require.NoError(t, err)
		var titles []string
		for _, item := range res.Tasks {
			require.Equal(t, "2026-12-11", item.Date)
			titles = append(titles, item.Title)
		}
		return titles
	}
	require.ElementsMatch(t, []string{"Daily", "Purchase"}, history())

	// Simulate rows written before task counts were introduced. The next sync
	// must fill them from PostgreSQL without reingesting the files.
	_, err = pool.Exec(ctx, "UPDATE notes SET completed_tasks = NULL, completed_tasks_source_hash = NULL")
	require.NoError(t, err)
	require.Empty(t, history())
	require.Zero(t, sync().Updated)
	assertCount("2026-12-11", 2)
	var pending int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM notes WHERE completed_tasks_source_hash IS DISTINCT FROM content_hash").Scan(&pending))
	require.Zero(t, pending)
	require.Zero(t, sync().Updated)
	assertCount("2026-12-11", 2)

	write("Shopping.md", "1. [x] Purchase [completion:: 2026-12-12] #shopping\n")
	require.Equal(t, 1, sync().Updated)
	assertCount("2026-12-11", 1)
	require.Equal(t, []string{"Daily"}, history())
	assertCount("2026-12-12", 1)
	write("Daily/01-Dec-2026.md", "- [ ] Daily\n")
	require.Equal(t, 1, sync().Updated)
	assertCount("2026-12-11", 0)
	require.Empty(t, history())
	require.NoError(t, os.Remove(filepath.Join(vault, "Shopping.md")))
	require.Equal(t, 1, sync().Deleted)
	assertCount("2026-12-12", 0)
}

func TestHistoryDatesAndMarkers(t *testing.T) {
	const id = "c1956a05-8c8f-465c-b1ab-7e64b9d1c7d7"
	note := taskidentity.WithTaskIdentity("- [x] Сходить в магазин [completion:: 2026-11-01]", taskidentity.Identity{ID: id}) + "\n" +
		"    1. [X] Чай [completion:: 2026-11-02] #покупки\n" +
		"- [ ] Не сделано [completion:: 2026-11-02]\n" +
		"- [x] Другая дата [completion:: 2026-11-03]\n" +
		"- [x] Пример `[completion:: 2026-11-02]`\n" +
		"- [x] Скрытая дата <!-- [completion:: 2026-11-01] -->\n\n" +
		"```\n- [x] Код [completion:: 2026-11-02]\n```\n"
	items := taskHistory(note, "2026-11-01", "2026-11-03")
	require.Len(t, items, 2)
	require.Equal(t, id, items[0].Id)
	require.Equal(t, "Сходить в магазин", items[0].Title)
	require.Empty(t, items[1].Id)
	require.Equal(t, "Чай #покупки", items[1].Title)
}

func TestHistoryRejectsInvalidWindow(t *testing.T) {
	for _, until := range []string{"2026-02-29", "2025-12-31", "2026-01-01", "2026-02-13"} {
		_, err := new(SearchServer).CompletedTasks(t.Context(), &pb.CompletedTasksRequest{DateFrom: "2026-01-01", DateUntil: until})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
}
