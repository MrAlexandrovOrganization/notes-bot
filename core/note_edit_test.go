package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"notes-bot/internal/diarymeta"
	apb "notes-bot/proto/automation/v1"
	pb "notes-bot/proto/notes"
)

func TestDiaryEditorPreservesTaskOriginRatingAndAppendReceipt(t *testing.T) {
	vault := filepath.Dir(setupNotesEnv(t))
	ctx := t.Context()
	s := NewDefaultNotesServerWithTaskEvents()
	const date = "02-Dec-2026"
	diary := &pb.NoteEditTarget{Target: &pb.NoteEditTarget_Date{Date: date}}
	pathTarget := &pb.NoteEditTarget{Target: &pb.NoteEditTarget_Relpath{Relpath: "Daily/" + date + ".md"}}
	file := filepath.Join(vault, pathTarget.GetRelpath())

	initial, err := s.ReadNoteEdit(ctx, diary)
	require.NoError(t, err)
	_, err = os.Stat(file)
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = s.SaveNoteEdit(ctx, &pb.SaveNoteEditRequest{Note: diary, Content: "Initial", ExpectedRevision: initial.Revision})
	require.NoError(t, err)
	_, err = s.UpdateRating(ctx, &pb.UpdateRatingRequest{Date: date, Rating: 7})
	require.NoError(t, err)
	for _, key := range []string{"test:first", "test:second"} {
		_, err = s.AddAutomationTaskOnce(ctx, &pb.AddTaskOnceRequest{
			Date: date, TaskText: "Same title", OperationId: key, AutomationRuleId: 42,
		})
		require.NoError(t, err)
	}
	voiceID := "edit-test:voice"
	voice := &pb.AppendRequest{Date: date, Text: "Voice transcript", OperationId: &voiceID}
	_, err = s.AppendToNote(ctx, voice)
	require.NoError(t, err)
	raw, err := os.ReadFile(file)
	require.NoError(t, err)
	beforeTasks, err := s.GetTasks(ctx, &pb.DateRequest{Date: date})
	require.NoError(t, err)
	require.Len(t, beforeTasks.Tasks, 2)
	require.NotEqual(t, beforeTasks.Tasks[0].Id, beforeTasks.Tasks[1].Id)
	editor, err := s.ReadNoteEdit(ctx, pathTarget)
	require.NoError(t, err)
	require.Contains(t, editor.Content, "Voice transcript")
	require.NotContains(t, editor.Content, "Same title")
	require.NotContains(t, editor.Content, notesMarker)
	_, err = s.SaveNoteEdit(ctx, &pb.SaveNoteEditRequest{Note: diary, Content: "stale", ExpectedRevision: initial.Revision})
	require.Equal(t, codes.Aborted, status.Code(err))

	text := "Дневник\n\n![[снимок.png]]\n![Photo](../attachments/a.png)\n"
	saved, err := s.SaveNoteEdit(ctx, &pb.SaveNoteEditRequest{Note: diary, Content: text, ExpectedRevision: editor.Revision})
	require.NoError(t, err)
	require.Equal(t, text, saved.Content)
	require.NotEqual(t, editor.Revision, saved.Revision)
	_, err = s.AppendToNote(ctx, voice)
	require.NoError(t, err)
	updated, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, strings.SplitN(string(raw), "---", 4)[:3], strings.SplitN(string(updated), "---", 4)[:3])
	require.NotContains(t, string(updated), voice.Text)
	require.Equal(t, 3, strings.Count(string(updated), appendMarkerPrefix))
	rating, err := s.GetRating(ctx, &pb.DateRequest{Date: date})
	require.NoError(t, err)
	require.EqualValues(t, 7, rating.Rating)
	afterTasks, err := s.GetTasks(ctx, &pb.DateRequest{Date: date})
	require.NoError(t, err)
	for i, task := range beforeTasks.Tasks {
		require.Equal(t, task.Id, afterTasks.Tasks[i].Id)
	}
	_, err = s.SetTaskStatus(ctx, &pb.SetTaskStatusRequest{
		Date: date, TaskId: afterTasks.Tasks[1].Id, TaskIndex: -1, Status: pb.TaskStatus_TASK_STATUS_COMPLETED,
	})
	require.NoError(t, err)
	events, err := (&TaskEventsServer{Enabled: true}).ReadEvents(ctx, &apb.ReadEventsRequest{})
	require.NoError(t, err)
	require.Len(t, events.Events, 1)
	change := events.Events[0].GetTaskStatusChanged()
	require.Equal(t, afterTasks.Tasks[1].Id, change.TaskId)
	require.EqualValues(t, 42, change.AutomationRuleId)
	require.Equal(t, date, change.GeneratedTaskDate)
}

func TestNoteEditorCASAndEmptyMarkdown(t *testing.T) {
	vault := setupRealConfig(t)
	ctx := t.Context()
	s := &NotesServer{}
	const relative = "A.md"
	target := &pb.NoteEditTarget{Target: &pb.NoteEditTarget_Relpath{Relpath: relative}}
	_, err := s.ReadNoteEdit(ctx, target)
	require.Equal(t, codes.NotFound, status.Code(err))
	file := filepath.Join(vault, relative)
	require.NoError(t, os.WriteFile(file, []byte("# Example\r\n\r\ntext\r\n"), 0600))
	before, err := s.ReadNoteEdit(ctx, target)
	require.NoError(t, err)
	require.Equal(t, "# Example\n\ntext\n", before.Content)
	same, err := s.SaveNoteEdit(ctx, &pb.SaveNoteEditRequest{Note: target, ExpectedRevision: before.Revision, Content: before.Content})
	require.NoError(t, err)
	require.Equal(t, before.Revision, same.Revision)
	results := make(chan error, 2)
	for _, text := range []string{"One", "Two"} {
		go func() {
			_, err := s.SaveNoteEdit(ctx, &pb.SaveNoteEditRequest{Note: target, ExpectedRevision: before.Revision, Content: text})
			results <- err
		}()
	}
	require.ElementsMatch(t, []codes.Code{codes.OK, codes.Aborted}, []codes.Code{status.Code(<-results), status.Code(<-results)})
	current, err := s.ReadNoteEdit(ctx, target)
	require.NoError(t, err)
	cleared, err := s.SaveNoteEdit(ctx, &pb.SaveNoteEditRequest{Note: target, ExpectedRevision: current.Revision})
	require.NoError(t, err)
	require.Empty(t, cleared.Content)
	raw, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Empty(t, raw)
	require.NoError(t, os.Symlink(file, filepath.Join(vault, "alias.md")))
	for _, invalid := range []string{"alias.md", "../outside.md", ".obsidian/private.md", "Templates/Daily.md"} {
		_, err := s.ReadNoteEdit(ctx, &pb.NoteEditTarget{Target: &pb.NoteEditTarget_Relpath{Relpath: invalid}})
		require.Error(t, err)
	}
}

func TestMetadataDoesNotInvalidatePendingBodyEdit(t *testing.T) {
	vault := setupRealConfig(t)
	s := &NotesServer{}
	ctx := t.Context()
	const path = "Daily/12-Dec-2026.md"
	require.NoError(t, os.MkdirAll(filepath.Join(vault, "Daily"), 0755))
	target := &pb.NoteEditTarget{Target: &pb.NoteEditTarget_Relpath{Relpath: path}}
	raw := "---\ntags: []\n---\n---\nДень"
	require.NoError(t, os.WriteFile(filepath.Join(vault, path), []byte(raw), 0600))
	first, err := s.ReadNoteEdit(ctx, target)
	require.NoError(t, err)
	next, err := diarymeta.Write(raw, diarymeta.Day{People: diarymeta.Field{State: "none", Key: "00000000-0000-4000-8000-000000000001"}})
	require.NoError(t, err)
	_, err = s.ReplaceMarkdown(ctx, &pb.ReplaceMarkdownRequest{Relpath: path, ExpectedRevision: first.Revision, Content: next})
	require.NoError(t, err)
	saved, err := s.SaveNoteEdit(ctx, &pb.SaveNoteEditRequest{Note: target, ExpectedRevision: first.Revision, Content: "Правка"})
	require.NoError(t, err)
	current, err := s.ReadNoteEdit(ctx, target)
	require.NoError(t, err)
	require.Equal(t, saved.Revision, current.Revision)
	got, err := os.ReadFile(filepath.Join(vault, path))
	require.NoError(t, err)
	require.Equal(t, strings.Replace(next, "День", "Правка", 1), string(got))
	_, err = s.SaveNoteEdit(ctx, &pb.SaveNoteEditRequest{Note: target, ExpectedRevision: first.Revision, Content: "старое"})
	require.Equal(t, codes.Aborted, status.Code(err))
}
