package core

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	"notes-bot/internal/personcard"
	pb "notes-bot/proto/notes"
)

var errPersonStorage = status.Error(codes.Internal, "person card storage unavailable")

// Open only real directories under the vault. Root pins the destination even
// if sync software renames a directory between inspection and publication.
func personFolder(ctx context.Context, create bool, parts ...string) (*os.Root, error) {
	root, err := os.OpenRoot(GetConfig(ctx).NotesDir)
	if err != nil {
		return nil, errPersonStorage
	}
	for _, part := range parts {
		if create {
			if err := root.Mkdir(part, 0755); err != nil && !errors.Is(err, fs.ErrExist) {
				root.Close()
				return nil, errPersonStorage
			}
		}
		info, err := root.Lstat(part)
		if errors.Is(err, fs.ErrNotExist) && !create {
			root.Close()
			return nil, nil
		}
		if err != nil || !info.IsDir() {
			root.Close()
			return nil, errPersonStorage
		}
		child, err := root.OpenRoot(part)
		root.Close()
		if err != nil {
			return nil, errPersonStorage
		}
		current, err := child.Stat(".")
		if err != nil || !os.SameFile(info, current) {
			child.Close()
			return nil, errPersonStorage
		}
		root = child
	}
	return root, nil
}

func personFile(dir *os.Root, name string) ([]byte, error) {
	before, err := dir.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fs.ErrNotExist
	}
	if err != nil || !before.Mode().IsRegular() {
		return nil, errPersonStorage
	}
	file, err := dir.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fs.ErrNotExist
	}
	if err != nil {
		return nil, errPersonStorage
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !os.SameFile(before, info) {
		return nil, errPersonStorage
	}
	b, err := io.ReadAll(io.LimitReader(file, markdownLimit+1))
	if err != nil || len(b) > markdownLimit || !utf8.Valid(b) {
		return nil, errPersonStorage
	}
	return b, nil
}

func scanPeople(ctx context.Context, dir *os.Root) ([]*pb.PersonCard, error) {
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return nil, errPersonStorage
	}
	var cards []*pb.PersonCard
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, status.FromContextError(err).Err()
		}
		name, ok := strings.CutSuffix(entry.Name(), ".md")
		if !ok || !entry.Type().IsRegular() || strings.HasPrefix(name, ".") || !utf8.ValidString(name) {
			continue
		}
		// Never report a partial scan as a rename.
		data, err := personFile(dir, entry.Name())
		if err != nil {
			return nil, errPersonStorage
		}
		cards = append(cards, personMetadata(name, data))
	}
	return cards, nil
}

func (s *NotesServer) ListPersonCards(ctx context.Context, _ *emptypb.Empty) (_ *pb.ListPersonCardsResponse, err error) {
	defer s.recordRPC(ctx, "ListPersonCards", &err)
	dir, err := personFolder(ctx, false, "Tags", "People")
	if err != nil {
		return nil, err
	}
	if dir == nil {
		return &pb.ListPersonCardsResponse{}, nil
	}
	defer dir.Close()
	cards, err := scanPeople(ctx, dir)
	if err != nil {
		return nil, err
	}
	return &pb.ListPersonCardsResponse{Cards: cards}, nil
}

func personTemplate(ctx context.Context) (string, error) {
	cfg := GetConfig(ctx)
	rel, err := filepath.Rel(cfg.NotesDir, cfg.TemplateDir)
	if err != nil || !filepath.IsLocal(rel) {
		return "", errPersonStorage
	}
	dir, err := personFolder(ctx, false, strings.Split(rel, string(filepath.Separator))...)
	if err != nil {
		return "", err
	}
	if dir == nil {
		return defaultPersonTemplate, nil
	}
	defer dir.Close()
	data, err := personFile(dir, "People.md")
	if errors.Is(err, fs.ErrNotExist) {
		return defaultPersonTemplate, nil
	}
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (s *NotesServer) CreatePersonCard(ctx context.Context, req *pb.CreatePersonCardRequest) (_ *emptypb.Empty, err error) {
	defer s.recordRPC(ctx, "CreatePersonCard", &err)
	name := norm.NFC.String(req.GetName())
	if !personcard.ValidName(name) || !validPersonID(req.GetId()) || req.Date != "" && validateDate(req.Date) != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid person card")
	}
	// Serialize case-insensitive name and ID checks across Notes processes.
	unlock, err := lockFile(ctx, filepath.Join(GetConfig(ctx).NotesDir, "person-cards"))
	if err != nil {
		return nil, errPersonStorage
	}
	defer unlock()
	dir, err := personFolder(ctx, true, "Tags", "People")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	cards, err := scanPeople(ctx, dir)
	if err != nil {
		return nil, err
	}
	exists := false
	for _, card := range cards {
		sameName := strings.EqualFold(norm.NFC.String(card.Name), name)
		if sameName && card.Id == req.Id {
			exists = true
			continue
		}
		for _, alias := range card.Aliases {
			if strings.EqualFold(norm.NFC.String(alias), name) {
				return nil, status.Error(codes.AlreadyExists, "person alias already exists")
			}
		}
		if sameName || card.Id == req.Id {
			return nil, status.Error(codes.AlreadyExists, "person card already exists")
		}
	}
	if exists {
		return &emptypb.Empty{}, nil
	}
	template, err := personTemplate(ctx)
	if err != nil {
		return nil, err
	}
	content, err := renderPersonCard(template, req.Date, req.Id)
	if err != nil {
		return nil, err
	}
	if len(content) > markdownLimit {
		return nil, status.Error(codes.FailedPrecondition, "person template too large")
	}
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}
	if err := publishPersonCard(dir, name+".md", content); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

// Link, unlike rename, cannot replace a file or symlink just created by
// another application. Readers only ever see the fully synced Markdown.
func publishPersonCard(dir *os.Root, name, content string) error {
	tmp := ".person-" + uuid.NewString()
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return errPersonStorage
	}
	defer dir.Remove(tmp)
	if _, err = f.WriteString(content); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return errPersonStorage
	}
	if err := dir.Link(tmp, name); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return status.Error(codes.AlreadyExists, "person file already exists")
		}
		return errPersonStorage
	}
	folder, err := dir.Open(".")
	if err != nil {
		return errPersonStorage
	}
	defer folder.Close()
	if err := folder.Sync(); err != nil {
		return errPersonStorage
	}
	return nil
}
