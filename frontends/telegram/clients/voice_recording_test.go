package clients

import (
	"bytes"
	"context"
	"io"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	pb "notes-bot/proto/notes"
)

type voiceUploadStub struct {
	pb.NotesServiceClient
	stream *voiceUploadStream
}

func (s *voiceUploadStub) StoreVoiceRecording(ctx context.Context, _ ...grpc.CallOption) (pb.NotesService_StoreVoiceRecordingClient, error) {
	s.stream = &voiceUploadStream{ctx: ctx}
	return s.stream, nil
}

type voiceUploadStream struct {
	pb.NotesService_StoreVoiceRecordingClient
	ctx       context.Context
	recording *pb.VoiceRecording
	audio     bytes.Buffer
	completed bool
}

func (s *voiceUploadStream) Context() context.Context { return s.ctx }

func (s *voiceUploadStream) Send(chunk *pb.VoiceRecordingChunk) error {
	if header := chunk.GetRecording(); header != nil {
		s.recording = header
	}
	_, err := s.audio.Write(chunk.GetAudio())
	return err
}

func (s *voiceUploadStream) CloseAndRecv() (*pb.VoiceRecordingReceipt, error) {
	s.completed = true
	return &pb.VoiceRecordingReceipt{Path: "Voice/synthetic.ogg"}, nil
}

func TestVoiceRecordingUploadDoesNotCommitTruncatedDownload(t *testing.T) {
	stub := &voiceUploadStub{}
	client := &CoreClient{stub: stub}
	header := &pb.VoiceRecording{Source: "telegram", Format: "ogg"}
	audio := bytes.Repeat([]byte{0xab, 0xcd}, 200000)

	path, err := client.StoreVoiceRecording(t.Context(), header, bytes.NewReader(audio))
	require.NoError(t, err)
	require.Equal(t, "Voice/synthetic.ogg", path)
	require.Same(t, header, stub.stream.recording)
	require.Equal(t, audio, stub.stream.audio.Bytes())
	require.True(t, stub.stream.completed)

	incomplete := io.MultiReader(bytes.NewReader(audio), iotest.ErrReader(io.ErrUnexpectedEOF))
	_, err = client.StoreVoiceRecording(t.Context(), header, incomplete)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	require.False(t, stub.stream.completed)
	require.ErrorIs(t, stub.stream.ctx.Err(), context.Canceled)
}
