package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"notes-bot/internal/timeutil"
	pb "notes-bot/proto/notes"
)

const (
	voiceArchiveDir       = "Voice"
	maxRecordingSize      = 256 << 20
	maxRecordingChunkSize = 1 << 20
	maxRecordingUpload    = 3 * time.Minute
)

var voiceArchiveSlots = make(chan struct{}, 4)

var recordingExtensions = map[string]map[string]string{
	"telegram": {"ogg": ".ogg", "mp4": ".mp4"},
	"mobile":   {"mp4": ".m4a"},
	"web": {
		"mp4": ".m4a", "webm": ".webm", "ogg": ".ogg", "wav": ".wav",
		"flac": ".flac", "aac": ".aac", "mp3": ".mp3",
	},
}

func (s *NotesServer) StoreVoiceRecording(stream pb.NotesService_StoreVoiceRecordingServer) (err error) {
	ctx := stream.Context()
	defer s.recordRPC(ctx, "StoreVoiceRecording", &err)
	release, err := acquireRecordingSlot(ctx)
	if err != nil {
		return err
	}
	defer release()
	if s.voiceArchiveRelay != nil {
		receipt, err := s.voiceArchiveRelay.store(ctx, stream.Recv)
		if err != nil {
			return err
		}
		return stream.SendAndClose(receipt)
	}
	return serveVaultRecording(stream, GetConfig(ctx))
}

func acquireRecordingSlot(ctx context.Context) (func(), error) {
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > maxRecordingUpload {
		return nil, status.Error(codes.InvalidArgument, "voice upload requires a deadline of at most three minutes")
	}
	select {
	case voiceArchiveSlots <- struct{}{}:
		return func() { <-voiceArchiveSlots }, nil
	case <-ctx.Done():
		return nil, status.FromContextError(ctx.Err()).Err()
	}
}

type recordingStream interface {
	Context() context.Context
	Recv() (*pb.VoiceRecordingChunk, error)
	SendAndClose(*pb.VoiceRecordingReceipt) error
}

func serveVaultRecording(stream recordingStream, cfg *Config) error {
	ctx := stream.Context()
	first, err := stream.Recv()
	if errors.Is(err, io.EOF) {
		return status.Error(codes.InvalidArgument, "voice recording metadata is required")
	}
	if err != nil {
		return recordingStreamError(ctx, err)
	}
	filename, err := storeVoiceRecording(ctx, cfg, first.GetRecording(), stream.Recv)
	if err != nil {
		return err
	}
	return stream.SendAndClose(&pb.VoiceRecordingReceipt{Path: filename})
}

func recordingPath(recording *pb.VoiceRecording, timezoneOffset int) (date, name string, err error) {
	id, err := uuid.Parse(recording.GetId())
	ext := recordingExtensions[recording.GetSource()][recording.GetFormat()]
	if err != nil || id == uuid.Nil || id.String() != recording.GetId() || ext == "" {
		return "", "", status.Error(codes.InvalidArgument, "invalid voice recording metadata")
	}
	capturedAt := recording.GetCapturedAt()
	if capturedAt == nil || !capturedAt.IsValid() {
		return "", "", status.Error(codes.InvalidArgument, "invalid voice recording time")
	}
	captured := capturedAt.AsTime().In(timeutil.FixedZone(timezoneOffset))
	if captured.Year() < 1 || captured.Year() > 9999 {
		return "", "", status.Error(codes.InvalidArgument, "invalid voice recording date")
	}
	return captured.Format(time.DateOnly), recording.GetSource() + "-" + id.String() + ext, nil
}

func storeVoiceRecording(ctx context.Context, cfg *Config, recording *pb.VoiceRecording, recv func() (*pb.VoiceRecordingChunk, error)) (string, error) {
	date, name, err := recordingPath(recording, cfg.TimezoneOffsetHours)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(cfg.NotesDir)
	if err != nil {
		return "", status.Error(codes.Unavailable, "vault unavailable")
	}
	defer root.Close()
	archive, err := openRecordingDirectory(root, voiceArchiveDir)
	if err != nil {
		return "", err
	}
	defer archive.Close()
	day, err := openRecordingDirectory(archive, date)
	if err != nil {
		return "", err
	}
	defer day.Close()

	// This suffix excludes an unfinished upload from vault synchronization.
	stage := ".voice-" + uuid.NewString() + ".notes-bot.lock"
	f, err := day.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", status.Error(codes.Unavailable, "could not open staging recording")
	}
	defer day.Remove(stage) //nolint:errcheck
	defer f.Close()

	digest := sha256.New()
	size, err := receiveVoiceAudio(ctx, io.MultiWriter(f, digest), recv)
	if err != nil {
		return "", err
	}
	if err = f.Sync(); err != nil {
		return "", status.Error(codes.Unavailable, "could not sync recording")
	}
	if err := ctx.Err(); err != nil {
		return "", status.FromContextError(err).Err()
	}
	// Publish atomically without replacing a recording from an earlier retry.
	// A hard link keeps staging and final publication on the same filesystem.
	if err = day.Link(stage, name); errors.Is(err, fs.ErrExist) {
		if err = verifyRecording(day, name, size, digest.Sum(nil)); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", status.Error(codes.Unavailable, "could not publish recording")
	}
	if err = day.Remove(stage); err != nil {
		return "", status.Error(codes.Unavailable, "could not remove staging recording")
	}
	if err = syncRecordingDirectories(day, archive, root); err != nil {
		return "", err
	}
	return path.Join(voiceArchiveDir, date, name), nil
}

func openRecordingDirectory(root *os.Root, name string) (*os.Root, error) {
	if err := root.Mkdir(name, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, status.Error(codes.Unavailable, "could not create voice archive directory")
	}
	info, err := root.Lstat(name)
	if err != nil || !info.IsDir() {
		return nil, status.Error(codes.Unavailable, "voice archive directory unavailable")
	}
	child, err := root.OpenRoot(name)
	if err != nil {
		return nil, status.Error(codes.Unavailable, "voice archive directory unavailable")
	}
	opened, err := child.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		child.Close()
		return nil, status.Error(codes.Unavailable, "voice archive directory unavailable")
	}
	return child, nil
}

func receiveVoiceAudio(ctx context.Context, out io.Writer, recv func() (*pb.VoiceRecordingChunk, error)) (int64, error) {
	var size int64
	for {
		if err := ctx.Err(); err != nil {
			return 0, status.FromContextError(err).Err()
		}
		chunk, err := recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, recordingStreamError(ctx, err)
		}
		audio := chunk.GetAudio()
		if len(audio) == 0 {
			return 0, status.Error(codes.InvalidArgument, "voice recording audio chunk is required")
		}
		size += int64(len(audio))
		if len(audio) > maxRecordingChunkSize || size > maxRecordingSize {
			return 0, status.Error(codes.ResourceExhausted, "voice recording exceeds upload limit")
		}
		if _, err = out.Write(audio); err != nil {
			return 0, status.Error(codes.Unavailable, "could not write recording")
		}
	}
	if size == 0 {
		return 0, status.Error(codes.InvalidArgument, "voice recording is empty")
	}
	return size, nil
}

func recordingStreamError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return status.FromContextError(ctx.Err()).Err()
	}
	if _, ok := status.FromError(err); ok {
		return err
	}
	return status.Error(codes.Unavailable, "voice recording stream interrupted")
}

func verifyRecording(day *os.Root, name string, size int64, digest []byte) error {
	conflict := status.Error(codes.AlreadyExists, "voice recording differs from archived original")
	info, err := day.Lstat(name)
	if err != nil {
		return status.Error(codes.Unavailable, "could not inspect archived recording")
	}
	if !info.Mode().IsRegular() || info.Size() != size {
		return conflict
	}
	f, err := day.Open(name)
	if err != nil {
		return status.Error(codes.Unavailable, "could not read archived recording")
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return status.Error(codes.Unavailable, "could not read archived recording")
	}
	archived := sha256.New()
	read, err := io.Copy(archived, io.LimitReader(f, size+1))
	if err != nil {
		return status.Error(codes.Unavailable, "could not read archived recording")
	}
	if read != size || !bytes.Equal(archived.Sum(nil), digest) {
		return conflict
	}
	return nil
}

func syncRecordingDirectories(roots ...*os.Root) error {
	for _, root := range roots {
		f, err := root.Open(".")
		if err != nil {
			return status.Error(codes.Unavailable, "could not open voice archive directory")
		}
		syncErr := f.Sync()
		closeErr := f.Close()
		if syncErr != nil || closeErr != nil {
			return status.Error(codes.Unavailable, "could not sync voice archive directory")
		}
	}
	return nil
}
