package webapp

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"notes-bot/frontends/telegram/clients"
	"notes-bot/frontends/telegram/resources"
	"notes-bot/frontends/web/views"
	"notes-bot/internal/noteedit"
	pb "notes-bot/proto/notes"
)

// JSON and form encoding can expand a single text byte to six wire bytes.
const noteEditWireLimit = 6*noteedit.MaxContentBytes + (16 << 10)

func parseNoteEditTarget(query url.Values) (*pb.NoteEditTarget, error) {
	date, hasDate := query["date"]
	relpath, hasPath := query["path"]
	switch {
	case hasDate && !hasPath && len(date) == 1 && date[0] != "" && len(date[0]) <= 32:
		return &pb.NoteEditTarget{Target: &pb.NoteEditTarget_Date{Date: date[0]}}, nil
	case hasPath && !hasDate && len(relpath) == 1 && relpath[0] != "" && len(relpath[0]) <= 4096:
		return &pb.NoteEditTarget{Target: &pb.NoteEditTarget_Relpath{Relpath: relpath[0]}}, nil
	default:
		return nil, status.Error(codes.InvalidArgument, "expected one note target")
	}
}

func editStatus(err error) int {
	switch status.Code(err) {
	case codes.InvalidArgument:
		return http.StatusBadRequest
	case codes.NotFound:
		return http.StatusNotFound
	case codes.FailedPrecondition:
		return http.StatusUnprocessableEntity
	case codes.Aborted:
		return http.StatusConflict
	default:
		return http.StatusServiceUnavailable
	}
}

func editMessage(code int) string {
	switch code {
	case http.StatusBadRequest:
		return resources.NoteEditInvalid
	case http.StatusNotFound:
		return resources.NoteEditMissing
	case http.StatusUnprocessableEntity:
		return resources.NoteEditUnsupported
	case http.StatusRequestEntityTooLarge:
		return resources.NoteEditTooLarge
	case http.StatusConflict:
		return resources.NoteEditConflict
	default:
		return resources.NoteEditUnavailable
	}
}

func editDecodeStatus(err error) int {
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusBadRequest
}

func validEditPayload(content, revision string) bool {
	return len(revision) > 0 && len(revision) <= 128 && len(content) <= noteedit.MaxContentBytes
}

func (a *App) mobileNoteEdit(w http.ResponseWriter, r *http.Request) {
	note, err := parseNoteEditTarget(r.URL.Query())
	if err != nil {
		mobileError(w, editStatus(err))
		return
	}
	core, ok := a.Core.(clients.NoteEditService)
	if !ok {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	var snapshot *pb.ReadMarkdownResponse
	if r.Method == http.MethodGet {
		snapshot, err = core.ReadNoteEdit(ctx, note)
	} else {
		var payload struct {
			Content  *string `json:"content"`
			Revision string  `json:"revision"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, noteEditWireLimit)
		if err = decodeMobileJSON(r.Body, &payload); err != nil {
			mobileError(w, editDecodeStatus(err))
			return
		}
		if payload.Content == nil {
			mobileError(w, http.StatusBadRequest)
			return
		}
		content := strings.ReplaceAll(*payload.Content, "\r\n", "\n")
		if !validEditPayload(content, payload.Revision) {
			mobileError(w, http.StatusBadRequest)
			return
		}
		snapshot, err = core.SaveNoteEdit(ctx, &pb.SaveNoteEditRequest{Note: note, Content: content, ExpectedRevision: payload.Revision})
	}
	if err != nil {
		mobileError(w, editStatus(err))
		return
	}
	mobileJSON(w, http.StatusOK, map[string]string{"content": snapshot.GetContent(), "revision": snapshot.GetRevision()})
}

func noteEditView(note *pb.NoteEditTarget) views.NoteEditData {
	if date := note.GetDate(); date != "" {
		return views.NoteEditData{
			Title: dayDateTitle(date), Tab: "day", Diary: true, EditURL: views.NoteEditURL("date", date),
			BackURL: "/day?date=" + url.QueryEscape(date),
		}
	}
	file := note.GetRelpath()
	return views.NoteEditData{
		Title: path.Base(file), Tab: "browse", Diary: path.Dir(file) == "Daily", EditURL: views.NoteEditURL("path", file),
		BackURL: "/browse/file?path=" + url.QueryEscape(file),
	}
}

func (a *App) handleNoteEdit(w http.ResponseWriter, r *http.Request) {
	note, err := parseNoteEditTarget(r.URL.Query())
	if err != nil {
		http.Error(w, resources.NoteEditInvalid, editStatus(err))
		return
	}
	core, ok := a.Core.(clients.NoteEditService)
	if !ok {
		http.Error(w, resources.NoteEditUnavailable, http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	snapshot, err := core.ReadNoteEdit(ctx, note)
	if err != nil {
		code := editStatus(err)
		http.Error(w, editMessage(code), code)
		return
	}
	data := noteEditView(note)
	data.Content, data.Revision = snapshot.GetContent(), snapshot.GetRevision()
	a.render(w, r, views.NoteEdit(data))
}

func (a *App) handleSaveNoteEdit(w http.ResponseWriter, r *http.Request) {
	note, err := parseNoteEditTarget(r.URL.Query())
	if err != nil {
		http.Error(w, resources.NoteEditInvalid, editStatus(err))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, noteEditWireLimit)
	if err = r.ParseForm(); err != nil {
		code := editDecodeStatus(err)
		http.Error(w, editMessage(code), code)
		return
	}
	data := noteEditView(note)
	data.Content = strings.ReplaceAll(r.PostFormValue("content"), "\r\n", "\n")
	data.Revision = r.PostFormValue("revision")
	code := http.StatusBadRequest
	if r.PostForm.Has("content") && validEditPayload(data.Content, data.Revision) {
		code = http.StatusServiceUnavailable
		if core, ok := a.Core.(clients.NoteEditService); ok {
			ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
			defer cancel()
			_, err = core.SaveNoteEdit(ctx, &pb.SaveNoteEditRequest{
				Note: note, Content: data.Content, ExpectedRevision: data.Revision,
			})
			if err == nil {
				http.Redirect(w, r, data.BackURL, http.StatusSeeOther)
				return
			}
			code = editStatus(err)
			if code == http.StatusConflict {
				if latest, err := core.ReadNoteEdit(ctx, note); err == nil {
					current := latest.GetContent()
					data.Current, data.Revision = &current, latest.GetRevision()
				}
			}
		}
	}
	data.Error = editMessage(code)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	a.render(w, r, views.NoteEdit(data))
}
