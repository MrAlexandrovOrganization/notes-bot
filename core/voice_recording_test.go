package core

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"
	pb "notes-bot/proto/notes"
)

func TestStoreVoiceRecordingRPC(t *testing.T) {
	vault := setupRealConfig(t)
	t.Setenv("TIMEZONE_OFFSET_HOURS", "3")
	client := testRecordingClient(t, NewDefaultNotesServer())
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	for _, tc := range []struct{ source, format, ext string }{
		{"telegram", "ogg", ".ogg"}, {"telegram", "mp4", ".mp4"},
		{"mobile", "mp4", ".m4a"}, {"web", "webm", ".webm"}, {"web", "mp4", ".m4a"},
	} {
		recording := sampleRecording(tc.source, tc.format)
		filename := "Voice/2026-12-04/" + tc.source + "-" + recording.Id + tc.ext
		upload := func(chunks ...[]byte) (*pb.VoiceRecordingReceipt, error) {
			t.Helper()
			stream, err := client.StoreVoiceRecording(ctx)
			require.NoError(t, err)
			require.NoError(t, stream.Send(&pb.VoiceRecordingChunk{Payload: &pb.VoiceRecordingChunk_Recording{Recording: recording}}))
			for _, chunk := range chunks {
				require.NoError(t, stream.Send(voiceAudio(chunk)))
			}
			return stream.CloseAndRecv()
		}
		out, err := upload([]byte("original"), []byte(" voice"))
		require.NoError(t, err)
		require.Equal(t, filename, out.GetPath())
		out, err = upload([]byte("original voice"))
		require.NoError(t, err)
		require.Equal(t, filename, out.GetPath())
		_, err = upload([]byte("modified voice"))
		require.Equal(t, codes.AlreadyExists, status.Code(err))
		stored, err := os.ReadFile(filepath.Join(vault, filename))
		require.NoError(t, err)
		require.Equal(t, "original voice", string(stored))
	}
	entries, err := os.ReadDir(filepath.Join(vault, "Voice", "2026-12-04"))
	require.NoError(t, err)
	require.Len(t, entries, 5)

	stream, err := client.StoreVoiceRecording(t.Context())
	require.NoError(t, err)
	_, err = stream.CloseAndRecv()
	require.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestVoiceArchiveRelaysOnlyToAuthenticatedReceiver(t *testing.T) {
	localVault := setupRealConfig(t)
	remoteArchive := t.TempDir()
	ca, cert := testArchiveCertificate(t)
	configDir := t.TempDir()
	token := strings.Repeat("a", 64)
	require.NoError(t, os.WriteFile(filepath.Join(configDir, "ca.crt"), ca, 0600))
	require.NoError(t, os.WriteFile(filepath.Join(configDir, "token"), []byte(token+"\n"), 0600))

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	server := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{
		MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert},
	})))
	pb.RegisterVoiceArchiveServiceServer(server, NewVoiceArchiveServer(remoteArchive, 3, sha256.Sum256([]byte(token))))
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	address := listener.Addr().String()
	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM(ca))
	conn, err := grpc.NewClient(address, grpc.WithNoProxy(), grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{
		MinVersion: tls.VersionTLS13, RootCAs: roots,
	})))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	public := pb.NewVoiceArchiveServiceClient(conn)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	for _, unauthorized := range []context.Context{ctx, metadata.AppendToOutgoingContext(ctx,
		"authorization", "Bearer "+token, "authorization", "Bearer "+token)} {
		stream, err := public.StoreVoiceRecording(unauthorized)
		require.NoError(t, err)
		_, err = stream.CloseAndRecv()
		require.Equal(t, codes.Unauthenticated, status.Code(err))
	}
	entries, err := os.ReadDir(remoteArchive)
	require.NoError(t, err)
	require.Empty(t, entries)

	tryUpload := func(dir string, recording *pb.VoiceRecording) (*pb.VoiceRecordingReceipt, error) {
		t.Helper()
		relay, err := NewVoiceArchiveRelay(address, dir)
		require.NoError(t, err)
		t.Cleanup(func() { _ = relay.Close() })
		notes := NewDefaultNotesServer()
		notes.SetVoiceArchiveRelay(relay)
		stream, err := testRecordingClient(t, notes).StoreVoiceRecording(ctx)
		require.NoError(t, err)
		require.NoError(t, stream.Send(&pb.VoiceRecordingChunk{Payload: &pb.VoiceRecordingChunk_Recording{Recording: recording}}))
		err = stream.Send(voiceAudio([]byte("original voice in remote archive")))
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		return stream.CloseAndRecv()
	}

	recording := sampleRecording("mobile", "mp4")
	receipt, err := tryUpload(configDir, recording)
	require.NoError(t, err)
	require.Equal(t, "Voice/2026-12-04/mobile-"+recording.Id+".m4a", receipt.GetPath())
	data, err := os.ReadFile(filepath.Join(remoteArchive, receipt.GetPath()))
	require.NoError(t, err)
	require.Equal(t, "original voice in remote archive", string(data))
	unauthorizedRead, err := public.ReadVoiceRecording(ctx, recording)
	require.NoError(t, err)
	_, err = unauthorizedRead.Recv()
	require.Equal(t, codes.Unauthenticated, status.Code(err))
	relay, err := NewVoiceArchiveRelay(address, configDir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = relay.Close() })
	notes := NewDefaultNotesServer()
	notes.SetVoiceArchiveRelay(relay)
	read, err := testRecordingClient(t, notes).ReadVoiceRecording(ctx, recording)
	require.NoError(t, err)
	chunk, err := read.Recv()
	require.NoError(t, err)
	require.Equal(t, "original voice in remote archive", string(chunk.GetAudio()))
	_, err = read.Recv()
	require.ErrorIs(t, err, io.EOF)
	invalid := sampleRecording("mobile", "mp4")
	invalid.Id = "../../outside"
	bad, err := testRecordingClient(t, notes).ReadVoiceRecording(ctx, invalid)
	require.NoError(t, err)
	_, err = bad.Recv()
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = os.Stat(filepath.Join(localVault, "Voice"))
	require.ErrorIs(t, err, os.ErrNotExist)

	unknownCA, _ := testArchiveCertificate(t)
	require.NoError(t, os.WriteFile(filepath.Join(configDir, "ca.crt"), unknownCA, 0600))
	_, err = tryUpload(configDir, sampleRecording("telegram", "ogg"))
	require.Equal(t, codes.Unavailable, status.Code(err))
	_, err = os.Stat(filepath.Join(localVault, "Voice"))
	require.ErrorIs(t, err, os.ErrNotExist)
	entries, err = os.ReadDir(filepath.Join(remoteArchive, "Voice", "2026-12-04"))
	require.NoError(t, err)
	require.Len(t, entries, 1)
}

func testRecordingClient(t *testing.T, notes pb.NotesServiceServer) pb.NotesServiceClient {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	pb.RegisterNotesServiceServer(server, notes)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///core-recording",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return pb.NewNotesServiceClient(conn)
}

func testArchiveCertificate(t *testing.T) ([]byte, tls.Certificate) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, BasicConstraintsValid: true, IsCA: true,
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func TestVoiceRecordingRejectsInterruptedOrMalformedUpload(t *testing.T) {
	vault := t.TempDir()
	config := &Config{NotesDir: vault, TimezoneOffsetHours: 3}
	recording := sampleRecording("mobile", "mp4")
	for _, tc := range []struct {
		name   string
		chunks []*pb.VoiceRecordingChunk
		end    error
		want   codes.Code
	}{
		{"interrupted after audio", []*pb.VoiceRecordingChunk{voiceAudio([]byte("incomplete"))}, io.ErrUnexpectedEOF, codes.Unavailable},
		{"empty audio", nil, io.EOF, codes.InvalidArgument},
		{"repeated header", []*pb.VoiceRecordingChunk{{Payload: &pb.VoiceRecordingChunk_Recording{Recording: recording}}}, io.EOF, codes.InvalidArgument},
		{"oversized chunk", []*pb.VoiceRecordingChunk{voiceAudio(make([]byte, maxRecordingChunkSize+1))}, io.EOF, codes.ResourceExhausted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := 0
			_, err := storeVoiceRecording(t.Context(), config, recording, func() (*pb.VoiceRecordingChunk, error) {
				if i == len(tc.chunks) {
					return nil, tc.end
				}
				i++
				return tc.chunks[i-1], nil
			})
			require.Equal(t, tc.want, status.Code(err))
			entries, err := os.ReadDir(filepath.Join(vault, "Voice", "2026-12-04"))
			require.NoError(t, err)
			require.Empty(t, entries)
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := storeVoiceRecording(ctx, config, recording, func() (*pb.VoiceRecordingChunk, error) {
		cancel()
		return voiceAudio([]byte("cancelled")), nil
	})
	require.Equal(t, codes.Canceled, status.Code(err))
	entries, err := os.ReadDir(filepath.Join(vault, "Voice", "2026-12-04"))
	require.NoError(t, err)
	require.Empty(t, entries)
}

func TestVoiceRecordingValidatesPathAndTotalSize(t *testing.T) {
	for _, recording := range []*pb.VoiceRecording{
		nil, sampleRecording("../outside", "ogg"), sampleRecording("mobile", "../mp4"), sampleRecording("telegram", "flac"),
		{Id: "../name", Source: "mobile", Format: "mp4", CapturedAt: timestamppb.Now()},
		{Id: uuid.NewString(), Source: "mobile", Format: "mp4"},
	} {
		_, _, err := recordingPath(recording, 0)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
	chunk := voiceAudio(make([]byte, maxRecordingChunkSize))
	_, err := receiveVoiceAudio(t.Context(), io.Discard, func() (*pb.VoiceRecordingChunk, error) {
		return chunk, nil
	})
	require.Equal(t, codes.ResourceExhausted, status.Code(err))

	vault, outside := t.TempDir(), t.TempDir()
	require.NoError(t, os.Symlink(outside, filepath.Join(vault, "Voice")))
	_, err = storeVoiceRecording(t.Context(), &Config{NotesDir: vault}, sampleRecording("web", "ogg"), func() (*pb.VoiceRecordingChunk, error) {
		return nil, io.EOF
	})
	require.Equal(t, codes.Unavailable, status.Code(err))
	entries, err := os.ReadDir(outside)
	require.NoError(t, err)
	require.Empty(t, entries)
}

func sampleRecording(source, format string) *pb.VoiceRecording {
	return &pb.VoiceRecording{
		Id: uuid.NewString(), Source: source, Format: format,
		CapturedAt: timestamppb.New(time.Date(2026, 12, 3, 22, 0, 0, 0, time.UTC)),
	}
}

func voiceAudio(chunk []byte) *pb.VoiceRecordingChunk {
	return &pb.VoiceRecordingChunk{Payload: &pb.VoiceRecordingChunk_Audio{Audio: chunk}}
}
