package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"

	"notes-bot/core"
	"notes-bot/internal/applog"
	"notes-bot/internal/grpcutil"
	pb "notes-bot/proto/notes"
)

var (
	privateV4 = netip.MustParsePrefix("100.64.0.0/10")
	privateV6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

func main() {
	logger := applog.New("voice-archive")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, logger); err != nil {
		logger.Fatal("voice archive receiver stopped", zap.Error(err))
	}
}

func run(ctx context.Context, logger *zap.Logger) error {
	address := os.Getenv("VOICE_ARCHIVE_LISTEN_ADDR")
	if !isTailnetListenAddress(address) {
		return errors.New("VOICE_ARCHIVE_LISTEN_ADDR must specify a tailnet IP and port")
	}
	root, configDir := os.Getenv("VOICE_ARCHIVE_ROOT"), os.Getenv("VOICE_ARCHIVE_CONFIG_DIR")
	if !filepath.IsAbs(root) || !filepath.IsAbs(configDir) {
		return errors.New("VOICE_ARCHIVE_ROOT and VOICE_ARCHIVE_CONFIG_DIR must be absolute paths")
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return errors.New("voice archive root unavailable")
	}
	if err = dir.Close(); err != nil {
		return errors.New("voice archive root unavailable")
	}
	timezoneOffset := 3
	if offset := os.Getenv("TIMEZONE_OFFSET_HOURS"); offset != "" {
		timezoneOffset, err = strconv.Atoi(offset)
		if err != nil || timezoneOffset < -23 || timezoneOffset > 23 {
			return errors.New("invalid TIMEZONE_OFFSET_HOURS")
		}
	}
	certificate, err := tls.LoadX509KeyPair(filepath.Join(configDir, "server.crt"), filepath.Join(configDir, "server.key"))
	if err != nil {
		return errors.New("voice archive TLS key pair unavailable")
	}
	tokenHash, err := readTokenHash(configDir)
	if err != nil {
		return err
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", address)
	if err != nil {
		return err
	}
	defer listener.Close()
	server := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{
		MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{certificate},
	})))
	pb.RegisterVoiceArchiveServiceServer(server, core.NewVoiceArchiveServer(root, timezoneOffset, tokenHash))
	healthServer := health.NewServer()
	grpc_health_v1.RegisterHealthServer(server, healthServer)
	healthServer.SetServingStatus(pb.VoiceArchiveService_ServiceDesc.ServiceName, grpc_health_v1.HealthCheckResponse_SERVING)
	result := make(chan error, 1)
	go func() { result <- server.Serve(listener) }()
	logger.Info("voice archive receiver is ready")
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		healthServer.Shutdown()
		grpcutil.StopWithTimeout(logger, server, grpcutil.DefaultStopTimeout)
		return nil
	}
}

func isTailnetListenAddress(address string) bool {
	host, port, err := net.SplitHostPort(address)
	ip, ipErr := netip.ParseAddr(host)
	portNumber, portErr := strconv.ParseUint(port, 10, 16)
	return err == nil && ipErr == nil && portErr == nil && portNumber > 0 && (privateV4.Contains(ip) || privateV6.Contains(ip))
}

func readTokenHash(configDir string) ([sha256.Size]byte, error) {
	var hash [sha256.Size]byte
	data, err := os.ReadFile(filepath.Join(configDir, "token.sha256"))
	if err != nil {
		return hash, errors.New("voice archive token hash unavailable")
	}
	decoded, err := hex.DecodeString(strings.TrimSpace(string(data)))
	if err != nil || len(decoded) != len(hash) {
		return hash, errors.New("invalid voice archive token hash")
	}
	copy(hash[:], decoded)
	return hash, nil
}
