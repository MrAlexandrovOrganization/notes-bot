package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"notes-bot/internal/taskidentity"
	pb "notes-bot/proto/notes"
)

const modifyDate = "08-Dec-2026"

func modifySelection(content string, index int32, title, id string) *pb.DeleteTaskRequest {
	return &pb.DeleteTaskRequest{Date: modifyDate, TaskIndex: index, ExpectedText: title, TaskId: id, ExpectedContentHash: taskContentHash([]byte(taskidentity.Visible(content)))}
}

func TestModifyTaskPreservesTrackedSubtrees(t *testing.T) {
	path := filepath.Join(setupNotesEnv(t), modifyDate+".md")
	server := NewNotesServer(nil, &realNoteStore{}, nil, &realTaskStore{})
	const id = "e0759d72-092e-4e2f-a0cb-9ce12f59ed66"
	first := "- [?] parent\r\n"
	nested := taskidentity.WithTaskIdentity("\t- [X]   Старое  [completion:: 2026-12-08]", taskidentity.Identity{ID: id, Revision: 3, Origin: taskidentity.Origin{AutomationRuleID: 9, GeneratedTaskDate: modifyDate}}) + "\r\n"
	sibling := "\t- [-] sibling\r\n"
	second := "- [ ] second\r\n  - [?] sub\r\n"
	header := "---\r\nОценка: 7\r\n---\r\n"
	tail := "---\r\nDiary\r\n<!-- notes-bot:append:receipt -->\r\n"
	content := header + first + nested + sibling + second + tail
	require.NoError(t, os.WriteFile(path, []byte(content), 0600))
	verify := func(req *pb.ModifyTaskRequest, want string) {
		t.Helper()
		response, err := server.ModifyTask(t.Context(), req)
		require.NoError(t, err)
		require.True(t, response.Success)
		_, err = server.ModifyTask(t.Context(), req)
		require.Equal(t, codes.FailedPrecondition, status.Code(err))
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, want, string(raw))
		content = want
	}
	renamed := strings.Replace(nested, "Старое", "Новое 📝", 1)
	verify(&pb.ModifyTaskRequest{Selection: modifySelection(content, 1, "Старое", id), Change: &pb.ModifyTaskRequest_NewText{NewText: "Новое 📝"}}, header+first+renamed+sibling+second+tail)
	verify(&pb.ModifyTaskRequest{Selection: modifySelection(content, 2, "sibling", ""), Change: &pb.ModifyTaskRequest_Destination{Destination: 1}}, header+first+sibling+renamed+second+tail)
	verify(&pb.ModifyTaskRequest{Selection: modifySelection(content, 0, "parent", ""), Change: &pb.ModifyTaskRequest_Destination{Destination: 2}}, header+second+first+sibling+renamed+tail)
	verify(&pb.ModifyTaskRequest{Selection: modifySelection(content, 2, "parent", ""), Change: &pb.ModifyTaskRequest_Destination{Destination: 0}}, header+first+sibling+renamed+second+tail)
}

func TestModifyTaskRefusesAmbiguousChanges(t *testing.T) {
	path := filepath.Join(setupNotesEnv(t), modifyDate+".md")
	server := NewNotesServer(nil, &realNoteStore{}, nil, &realTaskStore{})
	content := "---\n---\n- [?] A\n  - [?] a\n- [?] B\n  - [?] b\n## Heading\n- [?] C\n---\nDiary"
	require.NoError(t, os.WriteFile(path, []byte(content), 0600))
	for _, test := range []struct {
		from, to int32
		title    string
	}{{0, 1, "A"}, {1, 3, "a"}, {3, 0, "b"}, {4, 0, "C"}, {1, 9, "a"}, {0, 2, "wrong"}} {
		_, err := server.ModifyTask(t.Context(), &pb.ModifyTaskRequest{Selection: modifySelection(content, test.from, test.title, ""), Change: &pb.ModifyTaskRequest_Destination{Destination: test.to}})
		require.Equal(t, codes.FailedPrecondition, status.Code(err), test)
	}
	for _, title := range []string{"", "  ", "A\n- [?] injection", "---", "<!-- notes-bot:task:", "[completion:: date]", strings.Repeat("ё", 501)} {
		_, err := server.ModifyTask(t.Context(), &pb.ModifyTaskRequest{Selection: modifySelection(content, 0, "A", ""), Change: &pb.ModifyTaskRequest_NewText{NewText: title}})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, content, string(raw))
}

func TestModifyTaskConcurrentEditsUseSameRevisionOnce(t *testing.T) {
	path := filepath.Join(setupNotesEnv(t), modifyDate+".md")
	server := NewNotesServer(nil, &realNoteStore{}, nil, &realTaskStore{})
	const original = "---\n---\n- [?] A\n- [?] B\n---\nDiary"
	require.NoError(t, os.WriteFile(path, []byte(original), 0600))
	results := make(chan error, 2)
	for _, text := range []string{"X", "Y"} {
		go func() {
			_, err := server.ModifyTask(t.Context(), &pb.ModifyTaskRequest{Selection: modifySelection(original, 0, "A", ""), Change: &pb.ModifyTaskRequest_NewText{NewText: text}})
			results <- err
		}()
	}
	require.ElementsMatch(t, []codes.Code{codes.OK, codes.FailedPrecondition}, []codes.Code{status.Code(<-results), status.Code(<-results)})
}
