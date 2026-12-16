package tghandlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"notes-bot/frontends/telegram/clients"
	"notes-bot/frontends/telegram/resources"
	"notes-bot/frontends/telegram/tgfmt"
	"notes-bot/frontends/telegram/tgkeyboards"
	"notes-bot/frontends/telegram/tgstates"
	"notes-bot/internal/englishtutor"
	"notes-bot/internal/timeutil"
	"notes-bot/internal/voicejobs"
	notespb "notes-bot/proto/notes"
	pb "notes-bot/proto/whisper"
)

// AcceptVoice persists the input before Telegram is allowed to acknowledge it.
// Duplicate deliveries retain the original destination, mode and operation ID.
func (a *App) AcceptVoice(ctx context.Context, b *telego.Bot, update *telego.Update) error {
	ctx, span := otel.Tracer("telegram").Start(ctx, "voice.accept")
	defer span.End()
	m := update.Message
	if m == nil || m.From == nil || !a.authorized(m.From.ID) {
		return nil
	}
	if m.Voice == nil && m.VideoNote == nil {
		return nil
	}
	unlock := a.LockUser(m.From.ID)
	defer unlock()
	existing, err := a.VoiceJobs.Find(ctx, m.Chat.ID, m.MessageID)
	if err != nil {
		return err
	}
	if existing != nil {
		return nil
	}
	uc, err := a.State.GetContext(ctx, m.From.ID)
	if err != nil {
		return err
	}
	if uc.State == tgstates.StateEnglishMenu || uc.State == tgstates.StateEnglishReview {
		return sendText(ctx, b, m.Chat.ID, tgfmt.Escape(resources.EnglishReviewNoInput), tgkeyboards.EnglishMenu(), true)
	}
	j := &voicejobs.Job{ID: uuid.NewString(), ChatID: m.Chat.ID, MessageID: m.MessageID, UserID: m.From.ID, ActiveDate: uc.ActiveDate,
		Mode: "note", SentAt: time.Unix(m.Date, 0).UTC(), TimezoneOffset: a.Cfg.TimezoneOffsetHours, DayStartHour: a.Cfg.DayStartHour}
	if englishState(uc.State) {
		j.Mode = "english:" + uc.English.Kind
		j.ActiveDate = timeutil.TodayDateAt(j.SentAt, j.TimezoneOffset, j.DayStartHour)
		j.LearningState = string(uc.State)
		j.LearningContext, err = json.Marshal(uc.English)
		if err != nil {
			return err
		}
	}
	if uc.State == tgstates.StateAppendToNoteInput {
		if uc.ActiveRelpath == "" {
			uiCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			return sendText(uiCtx, b, m.Chat.ID, tgfmt.Escape(resources.VoiceMissingDestination), nil, true)
		}
		j.ActiveRelpath = uc.ActiveRelpath
	}
	if j.ActiveDate == "" {
		j.ActiveDate = timeutil.TodayDateAt(j.SentAt, j.TimezoneOffset, j.DayStartHour)
	}
	if uc.State == tgstates.StateReminderCreateNL {
		j.Mode = "reminder"
	}
	if uc.State == tgstates.StateSmartInput {
		j.Mode = "smart"
	}
	if m.Voice != nil {
		j.FileID = m.Voice.FileID
		j.Format = "ogg"
	} else {
		j.FileID = m.VideoNote.FileID
		j.Format = "mp4"
	}
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	j.Traceparent = carrier.Get("traceparent")
	j.Tracestate = carrier.Get("tracestate")
	// Create the delivery destination before publishing the job, so the
	// background worker always edits this message and cannot race its creation.
	uiCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	msg, err := b.SendMessage(uiCtx, &telego.SendMessageParams{ChatID: telego.ChatID{ID: j.ChatID}, Text: resources.VoiceReceiving, ParseMode: telego.ModeHTML,
		ReplyParameters: &telego.ReplyParameters{MessageID: j.MessageID, AllowSendingWithoutReply: true}, ReplyMarkup: durableCancelKeyboard(j.ID)})
	cancel()
	if err != nil {
		return err
	}
	j.StatusMessageID = msg.MessageID
	if err := a.VoiceJobs.Enqueue(ctx, j); err != nil {
		uiCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		// This status does not promise persistence until Enqueue succeeds.
		_ = editText(uiCtx, b, j.ChatID, j.StatusMessageID, tgfmt.Escape(resources.VoiceAcceptanceRetry), nil)
		return err
	}
	// Navigation belongs to acceptance, not to the background job. Once the
	// input is durable, a UI failure must not reject it or delay transcription.
	menuCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if strings.HasPrefix(j.Mode, "english:") {
		return sendText(menuCtx, b, j.ChatID, tgfmt.Escape(resources.EnglishVoiceAccepted), tgkeyboards.EnglishBack(), true)
	}
	kb := a.getMainMenuKeyboard(menuCtx)
	if err := sendText(menuCtx, b, j.ChatID, tgfmt.Escape(resources.VoiceContinue), &kb, true); err != nil {
		a.Logger.Warn("voice acceptance menu unavailable", zap.String("operation_id", j.ID))
	}
	return nil
}

// RunVoiceJobs performs bounded steps. Every progress transition is persisted;
// there is no overall job deadline and no terminal limit on dependency retries.
func (a *App) RunVoiceJobs(ctx context.Context, b *telego.Bot) {
	for ctx.Err() == nil {
		wait := time.Second
		j, err := a.VoiceJobs.Claim(ctx)
		if err != nil {
			a.Logger.Warn("voice queue unavailable")
			wait = 10 * time.Second
		}
		if j != nil {
			stepTimeout := 180 * time.Second
			if strings.HasPrefix(j.Mode, "english:") && j.ResultReady && j.Acked {
				stepTimeout = 5 * time.Minute
			}
			stepCtx, cancel := context.WithTimeout(ctx, stepTimeout)
			stepCtx = otel.GetTextMapPropagator().Extract(stepCtx, propagation.MapCarrier{"traceparent": j.Traceparent, "tracestate": j.Tracestate})
			stepCtx, span := otel.Tracer("telegram").Start(stepCtx, "voice.resume")
			done, delay, stepErr := a.voiceStep(stepCtx, b, j)
			span.End()
			cancel()
			if stepErr != nil {
				a.Logger.Warn("voice step will retry", zap.String("operation_id", j.ID))
				delay = 30 * time.Second
			}
			releaseCtx, releaseCancel := context.WithTimeout(context.Background(), 5*time.Second)
			if err := a.VoiceJobs.Release(releaseCtx, j, done && stepErr == nil, delay); err != nil {
				a.Logger.Warn("voice checkpoint unavailable", zap.String("operation_id", j.ID))
			}
			releaseCancel()
			wait = 10 * time.Millisecond
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (a *App) voiceStep(ctx context.Context, b *telego.Bot, j *voicejobs.Job) (bool, time.Duration, error) {
	retry := 5 * time.Second
	whisper, ok := a.Whisper.(clients.DurableWhisperService)
	if !ok {
		return false, retry, errors.New("durable whisper client required")
	}
	if j.StatusMessageID == 0 {
		msg, err := b.SendMessage(ctx, &telego.SendMessageParams{ChatID: telego.ChatID{ID: j.ChatID}, Text: resources.VoiceAccepted, ParseMode: telego.ModeHTML,
			ReplyParameters: &telego.ReplyParameters{MessageID: j.MessageID, AllowSendingWithoutReply: true}, ReplyMarkup: durableCancelKeyboard(j.ID)})
		if err != nil {
			return false, retry, err
		}
		j.StatusMessageID = msg.MessageID
		return false, 0, a.VoiceJobs.Save(ctx, j)
	}
	if j.CancelRequested && !j.ResultReady && (j.RemoteID != "" || !j.SubmitStarted) {
		if j.RemoteID != "" {
			if _, err := whisper.Cancel(ctx, j.RemoteID); err != nil {
				return false, retry, err
			}
		}
		j.Error = "cancelled"
		j.ResultReady = true
		return false, 0, a.VoiceJobs.Save(ctx, j)
	}
	if j.RemoteID == "" && !j.ResultReady {
		// Persist intent before the RPC: cancellation must resolve an accepted
		// upload whose response was lost, then cancel and acknowledge it.
		if !j.SubmitStarted {
			j.SubmitStarted = true
			return false, 0, a.VoiceJobs.Save(ctx, j)
		}
		a.updateDurableVoiceStatus(ctx, b, j, resources.VoiceDownloading)
		f, err := b.GetFile(ctx, &telego.GetFileParams{FileID: j.FileID})
		if err != nil {
			return false, retry, err
		}
		rc, err := a.downloadTelegramFile(ctx, b, *f, a.Logger)
		if err != nil {
			return false, retry, err
		}
		defer rc.Close()
		id, err := a.archiveAndSubmitDurableVoice(ctx, b, j, whisper, rc)
		if err != nil {
			return false, retry, err
		}
		j.RemoteID = id
		return false, 0, a.VoiceJobs.Save(ctx, j)
	}
	if !j.ResultReady {
		result, err := whisper.GetStatus(ctx, j.RemoteID)
		if err != nil {
			return false, retry, err
		}
		switch result.Status {
		case pb.JobStatus_DONE:
			j.Text = result.Text
			j.ResultReady = true
		case pb.JobStatus_FAILED:
			j.Error = "inference_failed"
			j.ResultReady = true
		default:
			text := resources.VoiceQueued
			switch result.Status {
			case pb.JobStatus_DOWNLOADING:
				text = resources.VoiceUploading
			case pb.JobStatus_RUNNING:
				text = resources.VoiceProgress(result.ProgressPercent)
			}
			a.updateDurableVoiceStatus(ctx, b, j, text)
			return false, retry, nil
		}
		// Commit the complete result BEFORE acknowledging backend retention.
		return false, 0, a.VoiceJobs.Save(ctx, j)
	}
	if !j.Acked && j.RemoteID != "" {
		ack, err := whisper.Ack(ctx, j.RemoteID)
		// A prior Ack may have committed before its reply was lost. Once the
		// complete result is local, expiry of that acknowledged backend row
		// must not prevent delivery.
		if err != nil && status.Code(err) != codes.NotFound {
			return false, retry, err
		}
		if !ack && err == nil {
			return false, retry, errors.New("ack rejected")
		}
		j.Acked = true
		return false, 0, a.VoiceJobs.Save(ctx, j)
	}
	// A completed transcription can still be cancelled while waiting for delivery.
	if j.CancelRequested && !j.NoteSaved {
		j.Error = "cancelled"
		j.Prepared = nil
		return true, 0, a.editDurableResult(ctx, b, j, tgfmt.Escape(resources.VoiceCancelled), nil)
	}
	front, err := a.VoiceJobs.IsFront(ctx, j)
	if err != nil || !front {
		return false, retry, err
	}
	if j.Error != "" || j.Text == "" {
		text := resources.VoiceFailed
		switch j.Error {
		case "cancelled":
			text = resources.VoiceCancelled
		case "":
			text = resources.VoiceEmpty
		}
		return true, 0, a.editDurableResult(ctx, b, j, tgfmt.Escape(text), nil)
	}
	if j.Mode == "note" {
		if !j.NoteSaved {
			saved, err := a.appendDurableVoice(ctx, j)
			if err != nil {
				return false, retry, err
			}
			if !saved {
				return false, retry, errors.New("note append rejected")
			}
			j.NoteSaved = true
			return false, 0, a.VoiceJobs.Save(ctx, j)
		}
		return true, 0, a.showDurableVoicePage(ctx, b, j, 0)
	}
	if strings.HasPrefix(j.Mode, "english:") && !validEnglishInput(j.Text) {
		return true, 0, a.showDurableVoicePage(ctx, b, j, 0)
	}
	if j.TranscriptOnly {
		return true, 0, a.showDurableVoicePage(ctx, b, j, 0)
	}
	if len(j.Prepared) == 0 {
		if strings.HasPrefix(j.Mode, "english:") {
			a.updateDurableVoiceStatus(ctx, b, j, resources.EnglishPreparing)
		}
		prepareCtx := ctx
		if j.Mode == "smart" || j.Mode == "reminder" {
			var cancel context.CancelFunc
			prepareCtx, cancel = context.WithTimeout(ctx, time.Minute)
			defer cancel()
		}
		prepared, err := a.prepareVoiceIntent(prepareCtx, j)
		if err != nil && ctx.Err() == nil && (j.Mode == "smart" || j.Mode == "reminder") {
			a.Logger.Warn("voice intent unavailable, delivering transcript", zap.String("operation_id", j.ID), zap.String("code", status.Code(err).String()))
			j.TranscriptOnly = true
			return false, 0, a.VoiceJobs.Save(ctx, j)
		}
		if err != nil {
			return false, retry, err
		}
		j.Prepared = prepared
		return false, 0, a.VoiceJobs.Save(ctx, j)
	}
	text := resources.VoiceSmartPreview
	if strings.HasPrefix(j.Mode, "english:") {
		text = resources.EnglishVoiceReady
	}
	if j.Mode == "reminder" {
		text = resources.VoiceReminderPreview
	}
	label := resources.VoiceOpen
	if strings.HasPrefix(j.Mode, "english:") {
		label = resources.EnglishVoiceOpen
	}
	kb := tu.InlineKeyboard(tu.InlineKeyboardRow(tu.InlineKeyboardButton(label).WithCallbackData("voice:open:" + j.ID)))
	return true, 0, a.editDurableResult(ctx, b, j, tgfmt.Escape(text), kb)
}

func (a *App) archiveAndSubmitDurableVoice(ctx context.Context, b *telego.Bot, j *voicejobs.Job, whisper clients.DurableWhisperService, audio io.Reader) (string, error) {
	if !j.Archived {
		archive, ok := a.Core.(clients.VoiceRecordingService)
		if !ok {
			return "", errors.New("voice recording store required")
		}

		// The local Bot API opens a regular file. For a hosted Bot API, keep one
		// download in a private, unlinked file so both services read the same bytes.
		replay, ok := audio.(io.ReadSeeker)
		if !ok {
			tmp, err := os.CreateTemp("", "notes-voice-original-*")
			if err != nil {
				return "", err
			}
			defer tmp.Close()
			if err := os.Remove(tmp.Name()); err != nil {
				return "", err
			}
			replay = tmp
			audio = io.TeeReader(audio, tmp)
		}
		recording := &notespb.VoiceRecording{
			Id: j.ID, Source: "telegram", Format: j.Format, CapturedAt: timestamppb.New(j.SentAt),
		}
		if _, err := archive.StoreVoiceRecording(ctx, recording, audio); err != nil {
			return "", err
		}
		// Commit before Whisper. A retry can download the same Telegram file ID
		// again and avoid writing a second copy of the archived audio.
		j.Archived = true
		if err := a.VoiceJobs.Save(ctx, j); err != nil {
			return "", err
		}
		if _, err := replay.Seek(0, io.SeekStart); err != nil {
			return "", err
		}
		audio = replay
	}

	a.updateDurableVoiceStatus(ctx, b, j, resources.VoiceSubmitting)
	id, _, err := whisper.SubmitOnce(ctx, audio, j.Format, "voice", "notes-bot:"+j.ID)
	return id, err
}

func (a *App) appendDurableVoice(ctx context.Context, j *voicejobs.Job) (bool, error) {
	if j.ActiveRelpath != "" {
		core, ok := a.Core.(clients.IdempotentNoteByPathService)
		if !ok {
			return false, errors.New("idempotent note-by-path service required")
		}
		return core.AppendToNoteByPathOnce(ctx, j.ActiveRelpath, j.Text, "voice:"+j.ID)
	}
	core, ok := a.Core.(clients.IdempotentNoteService)
	if !ok {
		return false, errors.New("idempotent note service required")
	}
	return core.AppendToNoteOnce(ctx, j.ActiveDate, j.Text, "voice:"+j.ID)
}

// Progress is best effort: Telegram failures must not stop transcription.
// LastStatus is checkpointed with the step, avoiding duplicate edits on resume.
func (a *App) updateDurableVoiceStatus(ctx context.Context, b *telego.Bot, j *voicejobs.Job, text string) {
	if text == j.LastStatus {
		return
	}
	statusCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := editText(statusCtx, b, j.ChatID, j.StatusMessageID, tgfmt.Escape(text), durableCancelKeyboard(j.ID)); err == nil {
		j.LastStatus = text
	}
}

func durableCancelKeyboard(id string) *telego.InlineKeyboardMarkup {
	return tu.InlineKeyboard(tu.InlineKeyboardRow(tu.InlineKeyboardButton("❌ Отменить").WithCallbackData("voice:stop:" + id)))
}

// Editing an existing message is idempotent. If it was deleted, recreate a
// status destination and checkpoint its ID before attempting final delivery.
func (a *App) editDurableResult(ctx context.Context, b *telego.Bot, j *voicejobs.Job, text tgfmt.HTML, kb *telego.InlineKeyboardMarkup) error {
	err := editText(ctx, b, j.ChatID, j.StatusMessageID, text, kb)
	if err != nil && isMissingVoiceMessage(err) {
		msg, sendErr := b.SendMessage(ctx, &telego.SendMessageParams{ChatID: telego.ChatID{ID: j.ChatID}, Text: resources.VoiceResult, ParseMode: telego.ModeHTML})
		if sendErr != nil {
			return sendErr
		}
		j.StatusMessageID = msg.MessageID
		if saveErr := a.VoiceJobs.Save(ctx, j); saveErr != nil {
			return saveErr
		}
		return editText(ctx, b, j.ChatID, j.StatusMessageID, text, kb)
	}
	return err
}

func (a *App) showDurableVoicePage(ctx context.Context, b *telego.Bot, j *voicejobs.Job, page int) error {
	runes := []rune(j.Text)
	total := max(1, (len(runes)+voiceCharsPerPage-1)/voiceCharsPerPage)
	page = max(0, min(page, total-1))
	header := resources.VoiceSaved
	if j.Mode != "note" {
		header = resources.VoiceResult
	}
	if j.TranscriptOnly {
		header = resources.VoiceUnprocessed
	}
	if strings.HasPrefix(j.Mode, "english:") {
		header = resources.EnglishVoiceTooLong
	}
	destination := tgfmt.Escape("")
	if j.Mode == "note" && j.ActiveRelpath != "" {
		destination = tgfmt.Join(tgfmt.Escape(" "), tgfmt.Code(tgfmt.Escape(j.ActiveRelpath)))
	}
	text := tgfmt.Join(tgfmt.Escape(header), destination, tgfmt.Escape(fmt.Sprintf(" [%d/%d]\n\n", page+1, total)), tgfmt.Blockquote(tgfmt.Escape(string(runes[page*voiceCharsPerPage:min((page+1)*voiceCharsPerPage, len(runes))]))))
	var kb *telego.InlineKeyboardMarkup
	if total > 1 {
		var nav []telego.InlineKeyboardButton
		if page > 0 {
			nav = append(nav, tu.InlineKeyboardButton("◀ Назад").WithCallbackData(fmt.Sprintf("voice:pages:%s:%d", j.ID, page-1)))
		}
		nav = append(nav, tu.InlineKeyboardButton(fmt.Sprintf("%d/%d", page+1, total)).WithCallbackData("voice:noop"))
		if page < total-1 {
			nav = append(nav, tu.InlineKeyboardButton("Далее ▶").WithCallbackData(fmt.Sprintf("voice:pages:%s:%d", j.ID, page+1)))
		}
		kb = tu.InlineKeyboard(nav)
	}
	return a.editDurableResult(ctx, b, j, text, kb)
}

type voicePrepared struct {
	English  *tgstates.EnglishContext   `json:"english,omitempty"`
	Intent   *clients.LLMIntentResult   `json:"intent,omitempty"`
	Reminder *clients.LLMReminderResult `json:"reminder,omitempty"`
}

func (a *App) prepareVoiceIntent(ctx context.Context, j *voicejobs.Job) (json.RawMessage, error) {
	local := j.SentAt.In(timeutil.FixedZone(j.TimezoneOffset))
	logical := local
	if local.Hour() < j.DayStartHour {
		logical = local.AddDate(0, 0, -1)
	}
	current := local.Format("2006-01-02 15:04")
	today := logical.Format("2006-01-02")
	tomorrow := logical.AddDate(0, 0, 1).Format("2006-01-02")
	after := logical.AddDate(0, 0, 2).Format("2006-01-02")
	var p voicePrepared
	if strings.HasPrefix(j.Mode, "english:") {
		e, err := englishVoiceInput(j)
		if err != nil {
			return nil, err
		}
		if !e.AwaitingTranslation && !e.Manual {
			prepared, prepareErr := a.prepareEnglishDraft(ctx, e)
			if prepareErr != nil {
				// A model outage must not hide a completed transcript or block the chat's
				// durable delivery queue. Opening it offers correction and an explicit retry.
				e.Question = resources.EnglishFailure
			} else {
				e = prepared
			}
		}
		p.English = &e
		return json.Marshal(p)
	}
	if j.Mode == "smart" {
		r, err := a.LLM.ClassifyIntent(ctx, j.Text, current)
		if err != nil {
			return nil, err
		}
		if r.Confidence < confidenceThreshold {
			r.Intent = clients.IntentUnknown
		}
		p.Intent = r
	}
	if j.Mode == "reminder" || (p.Intent != nil && p.Intent.Intent == clients.IntentReminder) {
		r, err := a.LLM.ParseReminder(ctx, j.Text, current, today, tomorrow, after)
		if err != nil {
			return nil, err
		}
		p.Reminder = r
	}
	return json.Marshal(p)
}

func (a *App) openDurableVoice(ctx context.Context, b *telego.Bot, q *telego.CallbackQuery, user int64, id string) error {
	j, err := a.VoiceJobs.Get(ctx, id, user)
	if err != nil || j == nil {
		return err
	}
	if q.Message == nil || q.Message.GetChat().ID != j.ChatID {
		return nil
	}
	var p voicePrepared
	if err = json.Unmarshal(j.Prepared, &p); err != nil {
		return err
	}
	if p.English != nil {
		if !strings.HasPrefix(j.Mode, "english:") {
			return errors.New("invalid learning destination")
		}
		if err = a.setEnglish(ctx, user, tgstates.StateEnglishPreview, *p.English); err != nil {
			return err
		}
		return replyToCallback(ctx, b, q, englishPreviewText(*p.English), englishPreviewKeyboard(*p.English))
	}
	err = a.restoreVoiceDraft(ctx, j, p)
	if err != nil {
		return err
	}
	if p.Intent != nil {
		text, kb := a.buildSmartPreview(p.Intent.Intent, j.Text, p.Intent, p.Reminder)
		kb = a.bindVoiceKeyboard(j.ID, kb)
		kb.InlineKeyboard = append(kb.InlineKeyboard, tu.InlineKeyboardRow(tu.InlineKeyboardButton(resources.VoiceOpen).WithCallbackData("voice:open:"+j.ID)))
		return replyToCallback(ctx, b, q, text, &kb)
	}
	if p.Reminder != nil {
		kb := a.bindVoiceKeyboard(j.ID, tgkeyboards.NLReminderConfirm())
		kb.InlineKeyboard = append(kb.InlineKeyboard, tu.InlineKeyboardRow(tu.InlineKeyboardButton(resources.VoiceOpen).WithCallbackData("voice:open:"+j.ID)))
		return replyToCallback(ctx, b, q, formatNLReminderPreview(p.Reminder), &kb)
	}
	return errors.New("missing prepared voice result")
}

// The durable snapshot, rather than the current Redis mode, determines whether
// a transcript starts a word/phrase or clarifies the original selected input.
func englishVoiceInput(j *voicejobs.Job) (tgstates.EnglishContext, error) {
	var e tgstates.EnglishContext
	if err := json.Unmarshal(j.LearningContext, &e); err != nil {
		return e, err
	}
	if (e.Kind != englishEntryMode && e.Kind != "word" && e.Kind != "phrase") || j.Mode != "english:"+e.Kind || !validEnglishInput(j.Text) {
		return e, errors.New("invalid learning input")
	}
	if j.LearningState == string(tgstates.StateEnglishInput) {
		e = newEnglishInput(e.Kind, j.ActiveDate, j.Text)
		e.AwaitingTranslation = false
	} else if j.LearningState == string(tgstates.StateEnglishPreview) || j.LearningState == string(tgstates.StateEnglishClarify) {
		if e.AwaitingTranslation || e.Manual {
			previous := e
			e = newEnglishInput(e.Kind, e.Date, j.Text)
			if e.AwaitingTranslation && previous.AwaitingTranslation {
				if source, english, ok := englishtutor.OrderPair(previous.Input, j.Text); ok {
					e.Input = previous.Input
					setManualEnglishPair(&e, source, english)
				}
			}
		} else if e.NeedsRussianSource {
			e.Input = j.Text
			if corrected, ok := englishtutor.CorrectedInput(j.Text); ok {
				e.Input = corrected
			}
			e.Instruction = ""
			e.Draft = nil
			e.Question = ""
			e.NeedsRussianSource = false
		} else if corrected, ok := englishtutor.CorrectedInput(j.Text); ok {
			corrected = strings.TrimSpace(corrected)
			if validEnglishInput(corrected) {
				e.Input = corrected
				e.Instruction = ""
				e.Draft = nil
			} else {
				e.Instruction = j.Text
			}
		} else {
			e.Instruction = j.Text
		}
	} else {
		return e, errors.New("invalid learning state")
	}
	e.Transcript = j.Text
	e.Nonce = englishNonce()
	e.OperationID = "voice:" + j.ID
	return e, nil
}
