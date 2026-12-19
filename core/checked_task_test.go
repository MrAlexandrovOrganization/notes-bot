package core

import (
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"notes-bot/internal/taskidentity"
	pb "notes-bot/proto/notes"
	"os"
	"path/filepath"
	"testing"
)

func TestCheckedTaskStaleDuplicatesAndIndentation(t *testing.T) {
	dir := setupNotesEnv(t)
	const date = "08-Dec-2026"
	path := filepath.Join(dir, date+".md")
	before := "---\n---\n- [?] first\n\t- [?] same\n  - [?] same\n---\nDiary\n"
	after := "---\n---\n\t- [?] same\n  - [?] same\n---\nDiary\n"
	server := NewNotesServer(nil, &realNoteStore{}, nil, &realTaskStore{})
	require.NoError(t, os.WriteFile(path, []byte(before), 0600))
	list, err := server.GetTasks(t.Context(), &pb.DateRequest{Date: date})
	require.NoError(t, err)
	require.Len(t, list.Tasks, 3)
	req := &pb.SetTaskStatusRequest{Date: date, TaskIndex: 1, ExpectedText: "same", ExpectedContentHash: list.ContentHash, Status: pb.TaskStatus_TASK_STATUS_COMPLETED}
	require.NoError(t, os.WriteFile(path, []byte(after), 0600))
	_, err = server.SetCheckedTask(t.Context(), req)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, after, string(raw))
	req.ExpectedContentHash = taskContentHash(raw)
	_, err = server.SetCheckedTask(t.Context(), req)
	require.NoError(t, err)
	raw, err = os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(raw), "\t- [?] same\n  - [x] same")
	const id = "e0759d72-092e-4e2f-a0cb-9ce12f59ed66"
	tracked := "---\n---\n\t- [?] " + taskidentity.WithTaskIdentity("same", taskidentity.Identity{ID: id}) + "\n  - [?] same\n---\nDiary\n"
	require.NoError(t, os.WriteFile(path, []byte(tracked), 0600))
	req.TaskId = id
	req.ExpectedContentHash = list.ContentHash
	_, err = server.SetCheckedTask(t.Context(), req)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	req.ExpectedContentHash = ""
	for range 2 {
		_, err = server.SetCheckedTask(t.Context(), req)
		require.NoError(t, err)
	}
	raw, err = os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(raw), "\t- [x] same")
	require.Contains(t, string(raw), "  - [?] same")
}
