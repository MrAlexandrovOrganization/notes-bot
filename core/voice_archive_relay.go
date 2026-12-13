package core

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	pb "notes-bot/proto/notes"
)

type VoiceArchiveRelay struct {
	conn   *grpc.ClientConn
	client pb.VoiceArchiveServiceClient
}

func NewVoiceArchiveRelay(address, configDir string) (*VoiceArchiveRelay, error) {
	host, port, err := net.SplitHostPort(address)
	portNumber, portErr := strconv.ParseUint(port, 10, 16)
	if err != nil || portErr != nil || portNumber == 0 || host == "" {
		return nil, errors.New("voice archive address must specify a host and port")
	}
	if !filepath.IsAbs(configDir) {
		return nil, errors.New("voice archive client config directory must be absolute")
	}
	ca, err := os.ReadFile(filepath.Join(configDir, "ca.crt"))
	if err != nil {
		return nil, errors.New("could not read voice archive CA")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("invalid voice archive CA")
	}
	data, err := os.ReadFile(filepath.Join(configDir, "token"))
	if err != nil {
		return nil, errors.New("could not read voice archive token")
	}
	token := strings.TrimSpace(string(data))
	if len(token) < 32 || len(token) > 1024 || strings.ContainsFunc(token, func(r rune) bool {
		return r <= ' ' || r > '~'
	}) {
		return nil, errors.New("invalid voice archive token")
	}
	conn, err := grpc.NewClient(address, grpc.WithNoProxy(),
		grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{
			MinVersion: tls.VersionTLS13,
			RootCAs:    roots,
			ServerName: host,
		})),
		grpc.WithPerRPCCredentials(voiceArchiveBearer(token)))
	if err != nil {
		return nil, errors.New("could not configure voice archive relay")
	}
	return &VoiceArchiveRelay{conn: conn, client: pb.NewVoiceArchiveServiceClient(conn)}, nil
}

func (r *VoiceArchiveRelay) Close() error {
	return r.conn.Close()
}

// SetVoiceArchiveRelay is called before the Core server starts accepting RPCs.
func (s *NotesServer) SetVoiceArchiveRelay(relay *VoiceArchiveRelay) {
	s.voiceArchiveRelay = relay
}

func (r *VoiceArchiveRelay) store(ctx context.Context, recv func() (*pb.VoiceRecordingChunk, error)) (*pb.VoiceRecordingReceipt, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	upstream, err := r.client.StoreVoiceRecording(ctx)
	if err != nil {
		return nil, voiceArchiveRelayError(ctx, err)
	}
	for {
		chunk, err := recv()
		if errors.Is(err, io.EOF) {
			receipt, err := upstream.CloseAndRecv()
			if err != nil {
				return nil, voiceArchiveRelayError(ctx, err)
			}
			if receipt.GetPath() == "" {
				return nil, status.Error(codes.Unavailable, "voice archive receipt missing")
			}
			return receipt, nil
		}
		if err != nil {
			return nil, recordingStreamError(ctx, err)
		}
		err = upstream.Send(chunk)
		if errors.Is(err, io.EOF) {
			_, err = upstream.CloseAndRecv()
			if err == nil {
				return nil, status.Error(codes.Unavailable, "voice archive closed upload early")
			}
		}
		if err != nil {
			return nil, voiceArchiveRelayError(ctx, err)
		}
	}
}

func voiceArchiveRelayError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return status.FromContextError(ctx.Err()).Err()
	}
	switch status.Code(err) {
	case codes.Canceled, codes.DeadlineExceeded, codes.InvalidArgument, codes.ResourceExhausted, codes.AlreadyExists:
		return err
	default:
		// A routing, TLS, or credential problem must leave the upload retryable.
		return status.Error(codes.Unavailable, "voice archive unavailable")
	}
}

type voiceArchiveBearer string

func (b voiceArchiveBearer) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	return map[string]string{"authorization": "Bearer " + string(b)}, nil
}

func (voiceArchiveBearer) RequireTransportSecurity() bool {
	return true
}

type VoiceArchiveServer struct {
	pb.UnimplementedVoiceArchiveServiceServer
	config    Config
	tokenHash [sha256.Size]byte
}

func NewVoiceArchiveServer(root string, timezoneOffset int, tokenHash [sha256.Size]byte) *VoiceArchiveServer {
	return &VoiceArchiveServer{config: Config{NotesDir: root, TimezoneOffsetHours: timezoneOffset}, tokenHash: tokenHash}
}

func (s *VoiceArchiveServer) StoreVoiceRecording(stream pb.VoiceArchiveService_StoreVoiceRecordingServer) error {
	ctx := stream.Context()
	if err := s.authorize(ctx); err != nil {
		return err
	}
	release, err := acquireRecordingSlot(ctx)
	if err != nil {
		return err
	}
	defer release()
	return serveVaultRecording(stream, &s.config)
}

func (s *VoiceArchiveServer) authorize(ctx context.Context) error {
	values := metadata.ValueFromIncomingContext(ctx, "authorization")
	if len(values) != 1 {
		return status.Error(codes.Unauthenticated, "voice archive authorization required")
	}
	token, ok := strings.CutPrefix(values[0], "Bearer ")
	digest := sha256.Sum256([]byte(token))
	if !ok || subtle.ConstantTimeCompare(digest[:], s.tokenHash[:]) != 1 {
		return status.Error(codes.Unauthenticated, "voice archive authorization rejected")
	}
	return nil
}

func (s *VoiceArchiveServer) ReadVoiceRecording(recording *pb.VoiceRecording, stream pb.VoiceArchiveService_ReadVoiceRecordingServer) error {
	ctx := stream.Context()
	if err := s.authorize(ctx); err != nil {
		return err
	}
	release, err := acquireRecordingSlot(ctx)
	if err != nil {
		return err
	}
	defer release()
	return readVaultRecording(ctx, &s.config, recording, stream.Send)
}
