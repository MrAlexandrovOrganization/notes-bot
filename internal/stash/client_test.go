package stash

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPrivateOrigin(t *testing.T) {
	off, err := New("")
	require.NoError(t, err)
	require.Nil(t, off)
	for _, origin := range []string{"http://127.0.0.1:8080", "http://100.64.0.7:8080"} {
		client, err := New(origin)
		require.NoError(t, err)
		require.NotNil(t, client)
	}
	for _, origin := range []string{"http://example.org:8080", "http://100.128.0.1:8080", "http://user:pass@100.64.0.7:8080", "http://100.64.0.7:8080?x", "http://100.64.0.7:0", "http://100.64.0.7:8080/file", "100.64.0.7:8080"} {
		_, err := New(origin)
		require.ErrorIs(t, err, ErrInvalid)
	}
}
