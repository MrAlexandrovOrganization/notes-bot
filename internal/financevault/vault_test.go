package financevault

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVaultRestoreAndTamper(t *testing.T) {
	dir, key := t.TempDir(), t.TempDir()
	v, err := Open(dir, key)
	require.NoError(t, err)
	_, err = Open(dir, key)
	require.Error(t, err, "second writer")
	ledger := json.RawMessage(`{"accounts":["synthetic account"]}`)
	event := Event{ID: "synthetic-id", Bank: "alfa", Amount: -123, Currency: "RUB", At: 1700000000}
	require.NoError(t, v.Append(event))
	state, err := v.Replace(0, ledger)
	require.NoError(t, err)
	require.Equal(t, int64(1), state.Revision)
	require.Equal(t, []Event{event}, state.Events)
	require.NoError(t, v.Close())
	sealed, err := os.ReadFile(v.file)
	require.NoError(t, err)
	require.NotContains(t, string(sealed), "synthetic")
	for _, name := range []string{v.file, filepath.Join(key, "ledger.key")} {
		info, err := os.Stat(name)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0600), info.Mode().Perm())
	}
	_, err = Open(dir, t.TempDir())
	require.Error(t, err, "missing key")
	_, err = Open(t.TempDir(), key)
	require.Error(t, err, "missing data")
	restored, err := Open(dir, key)
	require.NoError(t, err)
	got, err := restored.Snapshot()
	require.NoError(t, err)
	require.Equal(t, state, got)
	sealed[len(sealed)-1] ^= 1
	require.NoError(t, os.WriteFile(v.file, sealed, 0600))
	_, err = restored.Replace(1, ledger)
	require.Error(t, err, "never replace a corrupt snapshot")
	require.NoError(t, restored.Close())
	_, err = Open(dir, key)
	require.Error(t, err)
}

func TestVaultConcurrentInputs(t *testing.T) {
	v, err := Open(t.TempDir(), t.TempDir())
	require.NoError(t, err)
	defer v.Close()
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for i := range 8 {
		wg.Go(func() {
			if i%2 == 0 {
				results <- v.Append(Event{ID: "same", Bank: "wb", Amount: 10, Currency: "RUB", At: 1700000000})
			} else {
				_, err := v.Replace(0, json.RawMessage(`{}`))
				results <- err
			}
		})
	}
	wg.Wait()
	close(results)
	conflicts := 0
	for err := range results {
		if err != nil {
			require.ErrorIs(t, err, ErrConflict)
			conflicts++
		}
	}
	require.Equal(t, 3, conflicts)
	state, err := v.Snapshot()
	require.NoError(t, err)
	require.Len(t, state.Events, 1)
	require.Equal(t, int64(1), state.Revision)
}
