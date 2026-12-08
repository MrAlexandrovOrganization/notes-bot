package core

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"notes-bot/internal/taskidentity"
	pb "notes-bot/proto/notes"
)

func TestDeleteTaskChecksSelectionAndPreservesOtherContent(t *testing.T) {
	dir := setupNotesEnv(t)
	path := filepath.Join(dir, "08-Dec-2026.md")
	original := "---\nОценка: 7\n---\n- [?] first\n- [x] second\n---\nDiary\n<!-- notes-bot:append:receipt -->\n"
	require.NoError(t, os.WriteFile(path, []byte(original), 0640))
	server := NewNotesServer(nil, &realNoteStore{}, nil, &realTaskStore{})
	request := &pb.DeleteTaskRequest{Date: "08-Dec-2026", TaskIndex: 1, ExpectedText: "second", ExpectedContentHash: taskContentHash([]byte(original))}
	_, err := server.DeleteTask(t.Context(), request)
	require.NoError(t, err)
	updated, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "---\nОценка: 7\n---\n- [?] first\n---\nDiary\n<!-- notes-bot:append:receipt -->\n", string(updated))
	_, err = server.DeleteTask(t.Context(), request)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	updated, err = os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(updated), "- [?] first")
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0640), info.Mode().Perm())
}

func TestDeleteTrackedTaskByIdentity(t *testing.T) {
	dir := setupNotesEnv(t)
	path := filepath.Join(dir, "08-Dec-2026.md")
	const id = "e0759d72-092e-4e2f-a0cb-9ce12f59ed66"
	original := "---\n---\n- [?] " + taskidentity.WithTaskIdentity("one", taskidentity.Identity{ID: id}) + "\n---\nDiary\n"
	require.NoError(t, os.WriteFile(path, []byte(original), 0600))
	server := NewNotesServer(nil, &realNoteStore{}, nil, &realTaskStore{})
	_, err := server.DeleteTask(t.Context(), &pb.DeleteTaskRequest{Date: "08-Dec-2026", TaskIndex: 0, ExpectedText: "one", TaskId: id, ExpectedContentHash: taskContentHash([]byte(taskidentity.Visible(original)))})
	require.NoError(t, err)
	actual, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "---\n---\n---\nDiary\n", string(actual))
}

func TestDeleteTaskRejectsStaleAndChangedIdentity(t *testing.T) {
	dir := setupNotesEnv(t)
	path := filepath.Join(dir, "08-Dec-2026.md")
	original := "---\n---\n- [?] same\n- [?] same\n---\nDiary\n"
	require.NoError(t, os.WriteFile(path, []byte(original), 0600))
	server := NewNotesServer(nil, &realNoteStore{}, nil, &realTaskStore{})
	for _, req := range []*pb.DeleteTaskRequest{
		{Date: "08-Dec-2026", TaskIndex: 0, ExpectedText: "same", ExpectedContentHash: "stale"},
		{Date: "08-Dec-2026", TaskIndex: 0, ExpectedText: "same", TaskId: "wrong", ExpectedContentHash: taskContentHash([]byte(original))},
		{Date: "08-Dec-2026", TaskIndex: 0, ExpectedText: "other", ExpectedContentHash: taskContentHash([]byte(original))},
	} {
		_, err := server.DeleteTask(t.Context(), req)
		require.Equal(t, codes.FailedPrecondition, status.Code(err))
	}
	actual, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, original, string(actual))
	_, err = server.DeleteTask(t.Context(), &pb.DeleteTaskRequest{Date: "08-Dec-2026", TaskIndex: 1, ExpectedText: "same", ExpectedContentHash: taskContentHash([]byte(original))})
	require.NoError(t, err)
	actual, err = os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "---\n---\n- [?] same\n---\nDiary\n", string(actual))
}
