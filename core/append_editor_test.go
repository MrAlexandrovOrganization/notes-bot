package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"notes-bot/internal/taskidentity"
)

func TestAppendOnceKeepsEditorAvailable(t *testing.T) {
	for _, target := range []string{"day", "path"} {
		t.Run(target, func(t *testing.T) {
			daily := setupNotesEnv(t)
			store := &realNoteStore{}
			const date = "12-Oct-2026"
			path := filepath.Join(daily, date+".md")
			if target == "path" {
				path = filepath.Join(filepath.Dir(daily), "Lab.md")
			}
			send := func(text, id string) error {
				if target == "path" {
					return store.AppendByPathOnce(t.Context(), "Lab.md", text, id)
				}
				return store.AppendToNoteOnce(t.Context(), date, text, id)
			}
			read := func() string { data, e := os.ReadFile(path); require.NoError(t, e); return string(data) }
			original := "---\ntags: []\n---\n---\nOriginal\n"
			require.NoError(t, os.WriteFile(path, []byte(original), 0600))
			for _, bad := range []string{"a\x00b", "<!-- notes-bot:example -->", "\xff"} {
				require.Error(t, send(bad, "invalid"))
				require.Equal(t, original, read())
			}
			require.NoError(t, send("ok", "crlf"))
			size := len(read()) - len(original)
			crlf := strings.ReplaceAll(read(), "\n", "\r\n")
			require.NoError(t, os.WriteFile(path, []byte(crlf), 0600))
			require.NoError(t, send("ok", "crlf"))
			require.ErrorIs(t, send("changed", "crlf"), ErrOperationConflict)
			require.Equal(t, crlf, read())
			exact := original + strings.Repeat("x", markdownLimit-size-len(original)-1) + "\n"
			over := exact + "\n"
			require.NoError(t, os.WriteFile(path, []byte(over), 0600))
			require.Error(t, send("ok", "limit"))
			require.True(t, over == read())
			require.NoError(t, os.WriteFile(path, []byte(exact), 0600))
			require.NoError(t, send("ok", "limit"))
			require.Equal(t, markdownLimit, len(read()))
			require.NoError(t, send("ok", "limit"))
			info, e := os.Stat(path)
			require.NoError(t, e)
			require.Equal(t, os.FileMode(0600), info.Mode().Perm())
		})
	}
}

func TestAppendOnceRejectedNewDayLeavesNoFile(t *testing.T) {
	daily := setupNotesEnv(t)
	const date = "12-Oct-2026"
	store := &realNoteStore{}
	path := filepath.Join(daily, date+".md")
	require.Error(t, store.AppendToNoteOnce(t.Context(), date, "bad\x00", "nul"))
	require.NoFileExists(t, path)
	require.Error(t, store.AppendToNoteOnce(t.Context(), date, strings.Repeat("x", markdownLimit), "large"))
	require.NoFileExists(t, path)
	require.NoError(t, os.WriteFile(GetConfig(t.Context()).DailyTemplatePath, []byte("malformed"), 0600))
	require.Error(t, (&realTaskStore{}).AddTaskOnce(t.Context(), date, "title", "task", taskidentity.Identity{}))
	require.NoFileExists(t, path)
}
