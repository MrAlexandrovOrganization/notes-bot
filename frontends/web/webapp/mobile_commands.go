package webapp

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"notes-bot/frontends/telegram/clients"
	"notes-bot/frontends/web/views"
	"notes-bot/internal/commanddraft"
	"notes-bot/internal/commandstore"
	"notes-bot/internal/taskidentity"
	"notes-bot/internal/timeutil"
)

type commandStore interface {
	Proposal(context.Context, string) (commanddraft.Draft, error)
	Create(context.Context, string, string, []byte, commanddraft.Draft) error
	Decide(context.Context, string, bool, commanddraft.Draft) (string, error)
	Finish(context.Context, string, bool) error
}

func (a *App) registerCommands(mux *http.ServeMux) {
	slot := make(chan struct{}, 1)
	mux.HandleFunc("POST /mobile/v1/commands/preview", func(w http.ResponseWriter, r *http.Request) {
		if a.Commands == nil {
			mobileError(w, 503)
			return
		}
		var input struct {
			Text      string                  `json:"text"`
			Audio     []byte                  `json:"audio"`
			Recording *commandstore.Recording `json:"recording"`
		}
		select {
		case slot <- struct{}{}:
			defer func() { <-slot }()
		default:
			mobileError(w, 429)
			return
		}
		if decodeMobileJSON(http.MaxBytesReader(w, r.Body, (1<<20)+1024), &input) != nil || (len(input.Audio) > 0) == (strings.TrimSpace(input.Text) != "") || len(input.Audio) > maxCommandAudioBytes {
			mobileError(w, 400)
			return
		}
		// Transcription may finish on the other side of the diary day boundary.
		now := timeutil.LocalNow(a.Cfg.TimezoneOffsetHours)
		id := uuid.NewString()
		voice := len(input.Audio) > 0
		if input.Recording != nil {
			transcript, ready := a.commandPart(w, r, *input.Recording, input.Audio)
			if !ready {
				return
			}
			id = input.Recording.ID
			input.Text, input.Audio = transcript, nil
		} else if voice {
			if a.CommandWhisper == nil {
				mobileError(w, 503)
				return
			}
			transcript, err := transcribeCommand(r.Context(), a.CommandWhisper, input.Audio)
			if errors.Is(err, errInvalidVoice) {
				mobileError(w, 400)
				return
			}
			if err != nil {
				mobileError(w, 503)
				return
			}
			input.Text = transcript
		}
		if strings.TrimSpace(input.Text) == "" || (!voice && utf8.RuneCountInString(input.Text) > 2000) || strings.ContainsRune(input.Text, 0) {
			mobileError(w, 400)
			return
		}
		draft := commanddraft.Parse(input.Text, now, a.Cfg.DayStartHour)
		if ratingKind(draft.Kind) {
			if err := a.previewRating(r.Context(), &draft); err != nil {
				mobileFailure(w, err)
				return
			}
		}
		if draft.Kind == "complete_task" {
			if err := a.findCommandTasks(r.Context(), &draft); err != nil {
				mobileFailure(w, err)
				return
			}
			// A past-tense suffix alone does not establish a task reference.
			if draft.Recognizer == "report-v1" && len(draft.Candidates) == 0 {
				draft = commanddraft.Draft{
					Kind: "unknown", Title: input.Text, Recognizer: draft.Recognizer,
					Date: timeutil.LogicalDayAt(now, a.Cfg.DayStartHour).Format(time.DateOnly),
				}
			}
		}
		if draft.Kind == "unknown" && draft.Recognizer == "" && a.CommandModel != nil && utf8.RuneCountInString(input.Text) <= 2000 {
			ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
			suggestion, err := a.CommandModel.Command(ctx, input.Text, now, a.Cfg.DayStartHour)
			cancel()
			if err == nil {
				draft = suggestion
				if draft.Kind == "reminder" {
					_, linked := commanddraft.ReminderInput(input.Text)
					draft.Title, _ = commanddraft.ReminderInput(draft.Title)
					draft.CreateTask = &linked
				}
			}
		}
		err := a.Commands.Create(r.Context(), id, input.Text, input.Audio, draft)
		if input.Recording != nil && errors.Is(err, commandstore.ErrExists) {
			draft, err = a.Commands.Proposal(r.Context(), id)
		}
		if err != nil {
			mobileError(w, 503)
			return
		}
		mobileJSON(w, 200, map[string]any{"supports_create_task": true, "id": id, "text": input.Text, "draft": draft, "offset": a.Cfg.TimezoneOffsetHours})
	})
	mux.HandleFunc("POST /mobile/v1/commands/{id}/decision", a.commandDecision)
}

func (a *App) commandDecision(w http.ResponseWriter, r *http.Request) {
	var decision struct {
		Accept *bool              `json:"accept"`
		Draft  commanddraft.Draft `json:"draft"`
	}
	if !mobileDecode(w, r, &decision) {
		return
	}
	id := r.PathValue("id")
	if !mobileOperationID.MatchString(id) || decision.Accept == nil {
		mobileError(w, 400)
		return
	}
	if a.Commands == nil {
		mobileError(w, 503)
		return
	}
	d := decision.Draft
	accept := *decision.Accept
	var apply func(context.Context) (bool, error)
	if accept {
		if (!ratingKind(d.Kind) && (d.Rating != nil || d.PreviousRating != nil)) || d.Candidates != nil || (d.Kind != "reminder" && d.CreateTask != nil) {
			mobileError(w, 400)
			return
		}
		if d.Kind == "complete_task" || ratingKind(d.Kind) {
			var err error
			if ratingKind(d.Kind) {
				apply, err = a.prepareRating(r.Context(), id, d)
			} else {
				apply, err = a.prepareCompletion(r.Context(), id, d)
			}
			if errors.Is(err, commandstore.ErrNotFound) {
				mobileError(w, 404)
				return
			}
			if err != nil {
				mobileFailure(w, err)
				return
			}
		} else if d.Selection == "" {
			d.Title = strings.TrimSpace(d.Title)
			apply = a.prepareCommand(id, d)
		}
		if apply == nil {
			mobileError(w, 400)
			return
		}
	} else {
		d = commanddraft.Draft{}
	}
	state, err := a.Commands.Decide(r.Context(), id, accept, d)
	if errors.Is(err, commandstore.ErrNotFound) {
		mobileError(w, 404)
		return
	}
	if err != nil {
		mobileError(w, 503)
		return
	}
	if state == "claimed" && accept {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
		ok, applyErr := apply(ctx)
		ok = ok && applyErr == nil
		cancel()
		finish, stop := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
		defer stop()
		if err := a.Commands.Finish(finish, id, ok); err != nil {
			mobileError(w, 503)
			return
		}
		if !ok {
			mobileFailure(w, applyErr)
			return
		}
		state = "applied"
	}
	if (accept && state != "applied") || (!accept && state != "rejected") {
		mobileError(w, 409)
		return
	}
	mobileJSON(w, 200, map[string]string{"status": state})
}

// Validate all edits before claiming the preview. Only the claim winner runs the closure.
func (a *App) prepareCommand(id string, d commanddraft.Draft) func(context.Context) (bool, error) {
	if d.Title == "" || strings.ContainsAny(d.Title, "\r\n\x00") || utf8.RuneCountInString(d.Title) > 500 {
		return nil
	}
	day, err := time.Parse(time.DateOnly, d.Date)
	if err != nil || day.Year() < 1900 || day.Year() > 9999 {
		return nil
	}
	switch d.Kind {
	case "task":
		core, ok := a.Core.(clients.IdempotentTaskService)
		if !ok || d.Time != "" {
			return nil
		}
		date := day.Format("02-Jan-2006")
		return func(ctx context.Context) (bool, error) {
			if _, err := a.Core.EnsureNote(ctx, date); err != nil {
				return false, err
			}
			return core.AddTaskOnce(ctx, date, d.Title, "mobile-task:"+id, "")
		}
	case "reminder":
		// Older clients explicitly promise a reminder without a task.
		linked := d.CreateTask != nil && *d.CreateTask
		if linked && !taskidentity.ValidTitle(d.Title) {
			return nil
		}
		now := timeutil.LocalNow(a.Cfg.TimezoneOffsetHours)
		at, err := time.ParseInLocation("2006-01-02 15:04", d.Date+" "+d.Time, now.Location())
		if err != nil || !at.After(now) || a.Notifications == nil {
			return nil
		}
		params, err := formToScheduleParams(views.ReminderFormData{ScheduleType: "once", Date: d.Date, Hour: at.Hour(), Minute: at.Minute()}, a.Cfg.TimezoneOffsetHours)
		if err != nil {
			return nil
		}
		return func(ctx context.Context) (bool, error) {
			created, err := a.Notifications.CreateReminder(ctx, a.Cfg.RootID, d.Title, "once", params, linked)
			return created != nil && err == nil, err
		}
	}
	return nil
}
