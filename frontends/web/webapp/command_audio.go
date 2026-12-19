package webapp

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"notes-bot/frontends/telegram/clients"
	pb "notes-bot/proto/whisper"
)

const maxCommandAudioBytes = 768 << 10

type commandWhisper interface {
	Submit(context.Context, io.Reader, string, string) (string, int, error)
	GetStatus(context.Context, string) (*clients.JobResult, error)
	Ack(context.Context, string) (bool, error)
	Cancel(context.Context, string) (bool, error)
}

var errCommandTranscription = errors.New("command transcription unavailable")

func transcribeCommand(ctx context.Context, whisper commandWhisper, data []byte) (string, error) {
	text, err := transcribePart(ctx, whisper, data)
	if err == nil && text == "" {
		return "", errInvalidVoice
	}
	return text, err
}

// Silence is valid inside a longer recording.
func transcribePart(ctx context.Context, whisper commandWhisper, data []byte) (string, error) {
	if len(data) > maxCommandAudioBytes || !validVoiceAudio(data, false) {
		return "", errInvalidVoice
	}
	if whisper == nil {
		return "", errCommandTranscription
	}
	// Leave room for cleanup, optional model inference and delivery before the iOS deadline.
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	// No durable voice outbox for a preview. Let abandoned jobs expire even
	// when the process exits before cleanup.
	id, _, err := whisper.Submit(ctx, bytes.NewReader(data), "mp4", "voice")
	if err != nil || id == "" {
		return "", errCommandTranscription
	}
	terminal := false
	defer func() {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer stop()
		if terminal {
			_, _ = whisper.Ack(cleanup, id)
		} else {
			_, _ = whisper.Cancel(cleanup, id)
		}
	}()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		result, err := whisper.GetStatus(ctx, id)
		if err != nil || result == nil {
			return "", errCommandTranscription
		}
		switch result.Status {
		case pb.JobStatus_DONE:
			terminal = true
			text := strings.TrimSpace(result.Text)
			return text, nil
		case pb.JobStatus_FAILED:
			terminal = true
			return "", errCommandTranscription
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-ticker.C:
		}
	}
}
