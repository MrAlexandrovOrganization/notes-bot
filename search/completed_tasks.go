package search

import (
	"context"
	_ "embed"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

var taskListParser = goldmark.New(goldmark.WithExtensions(extension.TaskList)).Parser()
var obscuredTaskText = regexp.MustCompile("<!--[^\\r\\n]*?-->|%%[^\\r\\n]*?%%|`+[^`\\r\\n]*`+")
var completionField = regexp.MustCompile(`\[completion::[ \t]*([0-9]{4}-[0-9]{2}-[0-9]{2})[ \t]*\]`)

//go:embed sql/completed_tasks_schema.sql
var completedTasksSchemaSQL string

//go:embed sql/pending_completed_tasks.sql
var pendingCompletedTasksSQL string

//go:embed sql/update_completed_tasks.sql
var updateCompletedTasksSQL string

func completedTasksByDay(content string) map[string]int {
	counts := make(map[string]int)
	visitCompletedTasks(content, func(date string, _ []byte) { counts[date]++ })
	return counts
}

func visitCompletedTasks(content string, visit func(string, []byte)) {
	_, body, _ := splitFrontmatter(content)
	source := []byte(body)
	doc := taskListParser.Parse(text.NewReader(source))
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		task, ok := node.(*extast.TaskCheckBox)
		if !entering || !ok || !task.IsChecked || task.Parent().Lines().Len() == 0 {
			return ast.WalkContinue, nil
		}
		line := task.Parent().Lines().At(0)
		fields := completionField.FindAllSubmatch(obscuredTaskText.ReplaceAll(line.Value(source), nil), -1)
		for i := len(fields) - 1; i >= 0; i-- {
			date := string(fields[i][1])
			if day, err := time.Parse(time.DateOnly, date); err == nil && day.Year() > 0 {
				visit(date, line.Value(source))
				break
			}
		}
		return ast.WalkContinue, nil
	})
}

// Backfill pre-existing revisions from the stored search text in bounded batches.
// The hash guard prevents a concurrent ingest or deletion from restoring an old count.
func backfillCompletedTasks(ctx context.Context, pool *pgxpool.Pool) error {
	const batchSize = 250
	type revision struct {
		ID      int64
		Hash    []byte
		Content string
	}
	var afterID int64
	for {
		rows, err := pool.Query(ctx, pendingCompletedTasksSQL, afterID, batchSize)
		if err != nil {
			return fmt.Errorf("list notes awaiting task counts: %w", err)
		}
		notes, err := pgx.CollectRows(rows, pgx.RowToStructByPos[revision])
		if err != nil {
			return fmt.Errorf("read notes awaiting task counts: %w", err)
		}
		if len(notes) == 0 {
			return nil
		}

		batch := &pgx.Batch{}
		for _, note := range notes {
			batch.Queue(updateCompletedTasksSQL, note.ID, note.Hash, completedTasksByDay(note.Content))
		}
		if err := pool.SendBatch(ctx, batch).Close(); err != nil {
			return fmt.Errorf("backfill task counts: %w", err)
		}
		afterID = notes[len(notes)-1].ID
	}
}
