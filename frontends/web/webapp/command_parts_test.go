package webapp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"notes-bot/frontends/telegram/clients"
	"notes-bot/internal/commandstore"
	pb "notes-bot/proto/whisper"
)

type memoryParts struct {
	fakeCommandStore
	texts []string
}

func (m *memoryParts) HasPart(_ context.Context, p commandstore.Recording) (bool, error) {
	return p.Index < len(m.texts), nil
}
func (m *memoryParts) SavePart(_ context.Context, p commandstore.Recording, _ []byte, text string) error {
	if p.Index != len(m.texts) {
		return commandstore.ErrIncomplete
	}
	m.texts = append(m.texts, text)
	return nil
}
func (m *memoryParts) Transcript(context.Context, commandstore.Recording) (string, error) {
	return strings.Join(m.texts, " "), nil
}

func TestCommandRecording(t *testing.T) {
	a := testApp(t)
	store := new(memoryParts)
	job := &clients.JobResult{Status: pb.JobStatus_DONE, Text: "Напомни завтра в 09:30"}
	whisper := &testCommandWhisper{result: job}
	a.Commands, a.CommandWhisper = store, whisper
	h := a.NewMobileRouter()
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
	id := uuid.NewString()
	send := func(index int, want int) string {
		data, err := json.Marshal(map[string]any{"audio": []byte("0000ftypM4A "), "recording": commandstore.Recording{ID: id, Index: index, Count: 2}})
		require.NoError(t, err)
		result := mobileRequest(h, "POST", "/mobile/v1/commands/preview", token, string(data))
		require.Equal(t, want, result.Code)
		return result.Body.String()
	}
	send(-1, 400)
	send(1, 409)
	require.JSONEq(t, `{"received":1}`, send(0, 200))
	whisper.submitted = false
	send(0, 200)
	require.False(t, whisper.submitted)
	require.Empty(t, store.id)
	job.Text = strings.Repeat("слово ", 410) + "конец"
	send(1, 200)
	require.Equal(t, id, store.id)
	require.Equal(t, "pending", store.state)
	require.Equal(t, "Напомни завтра в 09:30 "+job.Text, store.text)
	require.Equal(t, "09:30", store.proposed.Time)
	require.True(t, strings.HasSuffix(store.proposed.Title, "конец"))
}
