package clients

import (
	"context"
	"errors"
	"io"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "notes-bot/proto/notes"
)

func (c *CoreClient) StoreVoiceRecording(ctx context.Context, recording *pb.VoiceRecording, audio io.Reader) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	stream, err := c.stub.StoreVoiceRecording(ctx)
	if err != nil {
		return "", err
	}
	err = stream.Send(&pb.VoiceRecordingChunk{
		Payload: &pb.VoiceRecordingChunk_Recording{Recording: recording},
	})
	if err == nil {
		err = sendVoiceRecording(stream, audio)
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	receipt, err := stream.CloseAndRecv()
	if err != nil {
		return "", err
	}
	if receipt.GetPath() == "" {
		return "", status.Error(codes.Internal, "missing voice archive receipt")
	}
	return receipt.GetPath(), nil
}

func sendVoiceRecording(stream pb.NotesService_StoreVoiceRecordingClient, audio io.Reader) error {
	buffer := make([]byte, 256<<10)
	for {
		if err := stream.Context().Err(); err != nil {
			return err
		}
		n, readErr := audio.Read(buffer)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return readErr
		}
		if n > 0 {
			chunk := &pb.VoiceRecordingChunk{Payload: &pb.VoiceRecordingChunk_Audio{Audio: buffer[:n]}}
			if err := stream.Send(chunk); err != nil {
				return err
			}
		}
		if readErr != nil {
			return nil
		}
	}
}
