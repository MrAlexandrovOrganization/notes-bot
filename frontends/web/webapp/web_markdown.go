package webapp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"notes-bot/frontends/telegram/clients"
	"notes-bot/frontends/web/views"
	"notes-bot/internal/timeutil"
	pb "notes-bot/proto/notes"
)

func (a *App) registerWebMarkdownRoutes(protected *http.ServeMux) {
	protected.HandleFunc("GET "+views.NoteImagePath, a.handleWebNoteImage)
	protected.HandleFunc("POST /notes/task", a.handleMarkdownTask)
}

var markdownTaskMarker = regexp.MustCompile(`^([\t ]*(?:[-+*]|[0-9]+[.)])[\t ]+\[)([ xX])(\])`)
var markdownTaskCompletion = regexp.MustCompile(`(?:  )?\[completion::[ \t]*[0-9]{4}-[0-9]{2}-[0-9]{2}\]`)

func toggleMarkdownLine(line, date string) (string, bool) {
	match := markdownTaskMarker.FindStringSubmatchIndex(line)
	if match == nil {
		return "", false
	}
	state := line[match[4]:match[5]]
	if state == " " {
		line = line[:match[4]] + "x" + line[match[5]:]
		if !markdownTaskCompletion.MatchString(line) {
			end := len(strings.TrimRight(line, " \t"))
			line = line[:end] + "  [completion:: " + date + "]" + line[end:]
		}
	} else {
		line = line[:match[4]] + " " + line[match[5]:]
		line = markdownTaskCompletion.ReplaceAllString(line, "")
	}
	return line, true
}

func (a *App) handleMarkdownTask(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Note, Line        string
		Occurrence, Count int
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	if json.NewDecoder(r.Body).Decode(&req) != nil || req.Note == "" || path.Ext(req.Note) != ".md" || req.Count < 1 || req.Occurrence < 0 || req.Occurrence >= req.Count {
		http.Error(w, "Некорректная задача", http.StatusBadRequest)
		return
	}
	lineBytes, err := base64.RawURLEncoding.DecodeString(req.Line)
	if err != nil || strings.ContainsAny(string(lineBytes), "\r\n") {
		http.Error(w, "Некорректная задача", http.StatusBadRequest)
		return
	}
	line := string(lineBytes)
	updated, ok := toggleMarkdownLine(line, timeutil.LocalNow(a.Cfg.TimezoneOffsetHours).Format("2006-01-02"))
	if !ok {
		http.Error(w, "Некорректная задача", http.StatusBadRequest)
		return
	}
	core, ok := a.Core.(clients.NoteEditService)
	if !ok {
		http.Error(w, "Сервис недоступен", http.StatusServiceUnavailable)
		return
	}
	target := &pb.NoteEditTarget{Target: &pb.NoteEditTarget_Relpath{Relpath: req.Note}}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	snapshot, err := core.ReadNoteEdit(ctx, target)
	if err != nil {
		http.Error(w, editMessage(editStatus(err)), editStatus(err))
		return
	}
	lines := strings.Split(snapshot.GetContent(), "\n")
	var positions []int
	for i, candidate := range lines {
		if candidate == line {
			positions = append(positions, i)
		}
	}
	if len(positions) != req.Count {
		http.Error(w, "Заметка изменилась. Обновите страницу.", http.StatusConflict)
		return
	}
	lines[positions[req.Occurrence]] = updated
	_, err = core.SaveNoteEdit(ctx, &pb.SaveNoteEditRequest{Note: target, Content: strings.Join(lines, "\n"), ExpectedRevision: snapshot.GetRevision()})
	if err != nil {
		http.Error(w, editMessage(editStatus(err)), editStatus(err))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) handleWebNoteImage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	query := r.URL.Query()
	note, ref := query.Get("note"), query.Get("reference")
	if path.Ext(note) != ".md" || ref == "" {
		http.NotFound(w, r)
		return
	}
	reader, ok := a.Core.(clients.NoteImageReader)
	if !ok {
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	image, err := reader.ReadNoteImage(r.Context(), note, ref)
	switch {
	case status.Code(err) == codes.NotFound:
		http.NotFound(w, r)
	case err != nil:
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
	case image.GetMediaType() != "image/jpeg" || len(image.GetData()) == 0:
		http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
	default:
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(image.GetData())
	}
}
