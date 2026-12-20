package core

import (
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	pb "notes-bot/proto/notes"
	"os"
	"path/filepath"
	"testing"
)

func TestCheckedRating(t *testing.T) {
	dir := setupNotesEnv(t)
	server := NewDefaultNotesServer()
	const day = "19-Dec-2026"
	path := filepath.Join(dir, day+".md")
	zero, seven, bad := int32(0), int32(7), int32(11)
	write := func(previous, value *int32, want codes.Code) {
		t.Helper()
		_, err := server.SetCheckedRating(t.Context(), &pb.SetCheckedRatingRequest{Date: day, ExpectedRating: previous, Rating: value})
		require.Equal(t, want, status.Code(err))
	}
	check := func(expected *int32) {
		t.Helper()
		r, err := server.GetRating(t.Context(), &pb.DateRequest{Date: day})
		require.NoError(t, err)
		require.Equal(t, expected != nil, r.HasRating)
		if expected != nil {
			require.Equal(t, *expected, r.Rating)
		}
	}
	write(&seven, nil, codes.FailedPrecondition)
	require.NoFileExists(t, path)
	write(nil, &bad, codes.InvalidArgument)
	write(nil, &zero, codes.OK)
	check(&zero)
	write(nil, &seven, codes.FailedPrecondition)
	write(&zero, &seven, codes.OK)
	check(&seven)
	write(&zero, nil, codes.FailedPrecondition)
	check(&seven)
	write(&seven, nil, codes.OK)
	check(nil)
	const original = "---\r\nОценка: 7\r\n---\r\n- [ ] хлеб\r\n---\r\nОценка: 4\r\n"
	require.NoError(t, os.WriteFile(path, []byte(original), 0644))
	write(&seven, nil, codes.OK)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "---\r\nОценка:\r\n---\r\n- [ ] хлеб\r\n---\r\nОценка: 4\r\n", string(data))
}
