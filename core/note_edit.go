package core

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"notes-bot/internal/diarymeta"
	pb "notes-bot/proto/notes"
)

const notesMarker = "<!-- notes-bot:"

var appendReceipt = regexp.MustCompile("^" + appendMarkerPrefix + "[a-f0-9]{64}:[a-f0-9]{64} -->\r?$")

type noteEditFile struct {
	path, date string
}

func editorFile(ctx context.Context, target *pb.NoteEditTarget) (noteEditFile, error) {
	cfg := GetConfig(ctx)
	var date, relative string
	switch selected := target.GetTarget().(type) {
	case *pb.NoteEditTarget_Date:
		date = selected.Date
		if err := validateDate(date); err != nil {
			return noteEditFile{}, status.Error(codes.InvalidArgument, "invalid diary date")
		}
		dir, err := filepath.Rel(cfg.NotesDir, cfg.DailyNotesDir)
		if err != nil {
			return noteEditFile{}, status.Error(codes.Internal, "unable to resolve diary directory")
		}
		relative = filepath.Join(dir, date+".md")
	case *pb.NoteEditTarget_Relpath:
		relative = selected.Relpath
	default:
		return noteEditFile{}, status.Error(codes.InvalidArgument, "note target is required")
	}
	path, err := markdownPath(ctx, relative)
	if err != nil {
		return noteEditFile{}, err
	}
	template, err := filepath.Abs(cfg.DailyTemplatePath)
	if err != nil {
		return noteEditFile{}, status.Error(codes.Internal, "unable to resolve diary template")
	}
	if path == template {
		return noteEditFile{}, status.Error(codes.FailedPrecondition, "the diary template is managed by Notes")
	}
	dailyDir, err := filepath.Abs(cfg.DailyNotesDir)
	if err != nil {
		return noteEditFile{}, status.Error(codes.Internal, "unable to resolve diary directory")
	}
	if filepath.Dir(path) == dailyDir {
		// A diary opened by its vault path uses the same editable section.
		name := strings.TrimSuffix(filepath.Base(path), ".md")
		if validateDate(name) == nil {
			date = name
		}
	}
	return noteEditFile{path: path, date: date}, nil
}

type editableNote struct {
	text, prefix, revision string
	receipts               []string
	mode                   os.FileMode
	missing, crlf          bool
}

func (file noteEditFile) read(ctx context.Context) (editableNote, error) {
	raw, mode, err := readMarkdown(file.path)
	if err != nil {
		return editableNote{}, err
	}
	note := editableNote{mode: mode, revision: raw.Revision, missing: raw.Revision == missingMarkdownRevision}
	content := raw.Content
	if note.missing {
		if file.date == "" {
			return editableNote{}, status.Error(codes.NotFound, "note not found")
		}
		content, err = dailyTemplateContent(ctx, file.date)
		if err != nil {
			return editableNote{}, status.Error(codes.Internal, "unable to read diary template")
		}
		if len(content) > markdownLimit || !utf8.ValidString(content) {
			return editableNote{}, status.Error(codes.FailedPrecondition, "unsupported diary template")
		}
		note.revision += ":" + taskContentHash([]byte(content))
	}
	if file.date != "" {
		if !note.missing {
			note.revision = file.editorRevision(content, raw.Revision)
		}
		// The diary task and rating readers share this delimiter layout.
		parts := strings.SplitN(content, "---", 4)
		if len(parts) != 4 {
			return editableNote{}, status.Error(codes.FailedPrecondition, "unsupported diary structure")
		}
		note.prefix = strings.Join(parts[:3], "---") + "---"
		content = parts[3]
		if body, ok := strings.CutPrefix(content, "\r\n"); ok {
			note.prefix, content = note.prefix+"\r\n", body
		} else if body, ok := strings.CutPrefix(content, "\n"); ok {
			note.prefix, content = note.prefix+"\n", body
		} else if content == "" {
			note.prefix += "\n"
		}
	}
	var body strings.Builder
	for line := range strings.SplitAfterSeq(content, "\n") {
		candidate := strings.TrimSuffix(line, "\n")
		if appendReceipt.MatchString(candidate) {
			note.receipts = append(note.receipts, candidate)
			continue
		}
		if strings.Contains(line, notesMarker) || strings.ContainsRune(line, 0) {
			return editableNote{}, status.Error(codes.FailedPrecondition, "note contains protected content")
		}
		body.WriteString(line)
	}
	content = body.String()
	lines := strings.Count(content, "\n")
	note.crlf = lines > 0 && lines == strings.Count(content, "\r\n")
	note.text = strings.ReplaceAll(content, "\r\n", "\n")
	return note, nil
}

func (note editableNote) snapshot() *pb.ReadMarkdownResponse {
	return &pb.ReadMarkdownResponse{Content: note.text, Revision: note.revision}
}

func (s *NotesServer) ReadNoteEdit(ctx context.Context, req *pb.NoteEditTarget) (_ *pb.ReadMarkdownResponse, err error) {
	defer s.recordRPC(ctx, "ReadNoteEdit", &err)
	file, err := editorFile(ctx, req)
	if err != nil {
		return nil, err
	}
	note, err := file.read(ctx)
	if err != nil {
		return nil, err
	}
	return note.snapshot(), nil
}

func (s *NotesServer) SaveNoteEdit(ctx context.Context, req *pb.SaveNoteEditRequest) (_ *pb.ReadMarkdownResponse, err error) {
	defer s.recordRPC(ctx, "SaveNoteEdit", &err)
	text := strings.ReplaceAll(req.GetContent(), "\r\n", "\n")
	if req.GetExpectedRevision() == "" || len(text) > markdownLimit || !utf8.ValidString(text) || strings.ContainsRune(text, 0) || strings.Contains(text, notesMarker) {
		return nil, status.Error(codes.InvalidArgument, "invalid note edit")
	}
	file, err := editorFile(ctx, req.GetNote())
	if err != nil {
		return nil, err
	}
	unlock, err := lockFile(ctx, file.path)
	if err != nil {
		if ctx.Err() != nil {
			return nil, status.FromContextError(ctx.Err()).Err()
		}
		if os.IsNotExist(err) {
			return nil, status.Error(codes.NotFound, "note directory not found")
		}
		return nil, status.Error(codes.Internal, "unable to lock note")
	}
	defer unlock()
	if file.date != "" {
		if err := recoverTaskIntent(ctx, file.path); err != nil {
			return nil, status.Error(codes.FailedPrecondition, "unable to recover diary task change")
		}
	}
	note, err := file.read(ctx)
	if err != nil {
		return nil, err
	}
	if note.revision != req.GetExpectedRevision() {
		return nil, status.Error(codes.Aborted, "note changed")
	}
	if !note.missing && note.text == text {
		if err := syncMarkdown(file.path); err != nil {
			return nil, status.Error(codes.Internal, "unable to sync note")
		}
		return note.snapshot(), nil
	}
	body := text
	if note.crlf {
		body = strings.ReplaceAll(body, "\n", "\r\n")
	}
	if len(note.receipts) > 0 {
		if body != "" && !strings.HasSuffix(body, "\n") {
			if note.crlf {
				body += "\r"
			}
			body += "\n"
			text += "\n"
		}
		body += strings.Join(note.receipts, "\n") + "\n"
	}
	updated := []byte(note.prefix + body)
	if len(updated) > markdownLimit {
		return nil, status.Error(codes.FailedPrecondition, "note exceeds the supported size")
	}
	if err := writeFileAtomic(file.path, updated, note.mode); err != nil {
		return nil, status.Error(codes.Internal, "unable to save note")
	}
	return &pb.ReadMarkdownResponse{Content: text, Revision: file.editorRevision(string(updated), taskContentHash(updated))}, nil
}

// The diary editor never owns review properties. Preserve its revision
// across changes to those alone. Raw Markdown CAS still covers every byte.
func (file noteEditFile) editorRevision(content, rawRevision string) string {
	if file.date != "" && (strings.Contains(content, "notes_people:") || strings.Contains(content, "notes_places:")) {
		if clean, err := diarymeta.Write(content, diarymeta.Day{}); err == nil {
			return taskContentHash([]byte(clean))
		}
	}
	return rawRevision
}
