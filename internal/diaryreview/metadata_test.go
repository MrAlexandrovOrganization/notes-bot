package diaryreview

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"notes-bot/internal/diarymeta"
)

type memoryDay struct {
	text      string
	writes    int
	loseReply bool
}

func (m *memoryDay) ReadDiaryMarkdown(_ context.Context, _ string) (string, string, error) {
	if m.text == "" {
		return "", "missing", nil
	}
	return m.text, digest(m.text), nil
}
func (m *memoryDay) ReplaceDiaryMarkdown(_ context.Context, _ string, revision, text string) error {
	if revision != digest(m.text) {
		return ErrConflict
	}
	m.text = text
	m.writes++
	if m.loseReply {
		m.loseReply = false
		return errors.New("connection lost")
	}
	return nil
}

const exampleDay = "---\r\ndate: 2024-02-29\r\ntitle: Тест\r\ntags: []\r\nОценка: 7\r\n---\r\n- [ ] дело\r\n---\r\nТекст"

func TestMetadataRecovery(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	require.NoError(t, s.Migrate(ctx))
	v := &memoryDay{}
	a := dailyAnswer(KindPlaces, `["Дача"]`)
	require.NoError(t, s.Apply(ctx, a))
	require.NoError(t, s.SyncMetadata(ctx, v, ""))
	require.Zero(t, v.writes)
	v.text, v.loseReply = exampleDay, true
	require.Error(t, s.SyncMetadata(ctx, v, a.Date))
	require.Equal(t, 1, v.writes)
	require.NoError(t, s.Apply(ctx, undo(a)))
	require.NoError(t, s.SyncMetadata(ctx, v, ""))
	require.NoError(t, s.SyncMetadata(ctx, v, ""))
	require.Equal(t, 2, v.writes)
	got, err := diarymeta.Read(v.text)
	require.NoError(t, err)
	require.Equal(t, "removed", got.Places.State)
	require.Empty(t, got.People.Key)
	without, err := diarymeta.Write(v.text, diarymeta.Day{})
	require.NoError(t, err)
	require.Equal(t, exampleDay, without)
	v.text = strings.Replace(v.text, "removed", "unknown", 1)
	require.NoError(t, s.Apply(ctx, dailyAnswer(KindPeople, "none")))
	require.ErrorIs(t, s.SyncMetadata(ctx, v, ""), ErrConflict)
	require.Equal(t, 2, v.writes)
}

func TestMetadataArchive(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	require.NoError(t, s.Migrate(ctx))
	v := &memoryDay{text: exampleDay}
	a := dailyAnswer(KindPlaces, `["Кафе","Зал"]`)
	_, err := s.pool.Exec(ctx, apply, append(a.args(), nil)...)
	require.NoError(t, err)
	require.NoError(t, s.SyncMetadata(ctx, v, ""))
	plan, err := s.MetadataArchive(ctx, v, "plan", "")
	require.NoError(t, err)
	require.Equal(t, 1, plan.Days)
	require.Equal(t, 2, plan.Places)
	require.Zero(t, v.writes)
	v.text += "!"
	_, err = s.MetadataArchive(ctx, v, "apply", plan.Token)
	require.ErrorIs(t, err, ErrConflict)
	require.Zero(t, v.writes)
	v.text = exampleDay
	_, err = s.MetadataArchive(ctx, v, "apply", plan.Token)
	require.NoError(t, err)
	require.Equal(t, 1, v.writes)
	require.Contains(t, v.text, "Кафе")
	v.text += "!"
	_, err = s.MetadataArchive(ctx, v, "rollback", plan.Token)
	require.ErrorIs(t, err, ErrConflict)
	v.text = strings.TrimSuffix(v.text, "!")
	_, err = s.MetadataArchive(ctx, v, "rollback", plan.Token)
	require.NoError(t, err)
	require.Equal(t, exampleDay, v.text)
	require.NoError(t, s.SyncMetadata(ctx, v, ""))
	require.Equal(t, 2, v.writes)
}
