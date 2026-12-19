package webapp

import (
	"context"
	"errors"
	"io"
	"testing"

	"notes-bot/frontends/telegram/clients"
	pb "notes-bot/proto/whisper"
)

type testCommandWhisper struct {
	result                      *clients.JobResult
	submitted, acked, cancelled bool
	stop                        context.CancelFunc
}

func (f *testCommandWhisper) Submit(_ context.Context, audio io.Reader, format, preset string) (string, int, error) {
	data, _ := io.ReadAll(audio)
	f.submitted = string(data) == "0000ftypM4A " && format == "mp4" && preset == "voice"
	return "job", 0, nil
}
func (f *testCommandWhisper) GetStatus(context.Context, string) (*clients.JobResult, error) {
	if f.stop != nil {
		f.stop()
	}
	return f.result, nil
}
func (f *testCommandWhisper) Ack(ctx context.Context, id string) (bool, error) {
	f.acked = ctx.Err() == nil && id == "job"
	return f.acked, nil
}
func (f *testCommandWhisper) Cancel(ctx context.Context, id string) (bool, error) {
	f.cancelled = ctx.Err() == nil && id == "job"
	return f.cancelled, nil
}
func TestTranscribeCommand(t *testing.T) {
	data := []byte("0000ftypM4A ")
	for _, bad := range [][]byte{nil, []byte("OggS00000000"), append(data, make([]byte, maxCommandAudioBytes)...)} {
		_, err := transcribeCommand(context.Background(), nil, bad)
		if !errors.Is(err, errInvalidVoice) {
			t.Fatalf("invalid input: %v", err)
		}
	}
	for _, tc := range []struct {
		status     pb.JobStatus
		text, want string
		err        error
	}{
		{pb.JobStatus_DONE, "  завтра  ", "завтра", nil},
		{pb.JobStatus_DONE, "   ", "", errInvalidVoice},
		{pb.JobStatus_FAILED, "", "", errCommandTranscription},
		{pb.JobStatus_RUNNING, "", "", context.Canceled},
	} {
		ctx, cancel := context.WithCancel(context.Background())
		fake := &testCommandWhisper{result: &clients.JobResult{Status: tc.status, Text: tc.text}}
		running := tc.status == pb.JobStatus_RUNNING
		if running {
			fake.stop = cancel
		}
		got, err := transcribeCommand(ctx, fake, data)
		cancel()
		if got != tc.want || !errors.Is(err, tc.err) || !fake.submitted || fake.acked == running || fake.cancelled != running {
			t.Fatalf("status %v: got %q err %v, fake %+v", tc.status, got, err, fake)
		}
	}
}
