package tghandlers

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"notes-bot/frontends/telegram/resources"
	"notes-bot/frontends/telegram/tgfmt"
	"notes-bot/frontends/telegram/tgkeyboards"
	"notes-bot/frontends/telegram/tgstates"
	"notes-bot/internal/timeutil"
	pb "notes-bot/proto/georeminders/v1"
	loc "notes-bot/proto/location/v1"
)

const (
	homeReviewTimeout  = 8 * time.Second
	homeReviewPageSize = 10
	homeReviewDate     = "02.01.2006"
)

func homeReviewPrivate(chat telego.Chat, userID int64) bool {
	return chat.ID == userID && chat.Type == telego.ChatTypePrivate
}

func (a *App) HandleHomeReviewCommand(ctx context.Context, bot *telego.Bot, update *telego.Update) {
	m := update.Message
	if m == nil || m.From == nil || !a.authorized(m.From.ID) || !homeReviewPrivate(m.Chat, m.From.ID) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, homeReviewTimeout)
	defer cancel()
	a.clearHomeReviewDraft(ctx, m.From.ID, 0)
	text, keyboard := a.homeReviewPage(ctx, m.From.ID, 0)
	_ = sendText(ctx, bot, m.Chat.ID, text, keyboard, true)
}

func (a *App) homeReviewPage(ctx context.Context, userID, beforeID int64) (tgfmt.HTML, *telego.InlineKeyboardMarkup) {
	if a.Geo == nil {
		return tgfmt.Escape(resources.HomeReviewUnavailable), nil
	}
	out, err := a.Geo.ListHomeReviewEpisodes(ctx, &pb.ListHomeReviewEpisodesRequest{
		UserId: userID, Request: &loc.ListHomeReviewEpisodesRequest{BeforeId: beforeID, Limit: homeReviewPageSize},
	})
	if err != nil {
		return tgfmt.Escape(resources.HomeReviewUnavailable), nil
	}
	text := resources.HomeReviewList
	if len(out.GetEpisodes()) == 0 {
		text = resources.HomeReviewEmpty
	}
	return tgfmt.Escape(text), tgkeyboards.HomeReviewEpisodes(out.GetEpisodes(), beforeID, out.GetNextBeforeId(), a.Cfg.TimezoneOffsetHours)
}

func (a *App) handleHomeReviewAction(ctx context.Context, bot *telego.Bot, q *telego.CallbackQuery, userID int64, parts []string) error {
	m, ok := q.Message.(*telego.Message)
	if !ok || m == nil || !a.authorized(userID) || !homeReviewPrivate(m.Chat, userID) || len(parts) < 3 {
		return nil
	}
	action := parts[1]
	id, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || id < 0 || (id == 0 && action != "list") {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, homeReviewTimeout)
	defer cancel()
	if a.Geo == nil {
		return sendText(ctx, bot, userID, tgfmt.Escape(resources.HomeReviewUnavailable), nil, true)
	}
	if action == "list" {
		a.clearHomeReviewDraft(ctx, userID, 0)
		text, keyboard := a.homeReviewPage(ctx, userID, id)
		if len(m.Photo) > 0 {
			return sendText(ctx, bot, userID, text, keyboard, true)
		}
		return editText(ctx, bot, userID, m.MessageID, text, keyboard)
	}
	switch action {
	case "open", "time", "home", "away", "pending":
	default:
		return nil
	}
	var revision int64
	if action != "open" {
		if len(parts) != 4 {
			return nil
		}
		revision, err = strconv.ParseInt(parts[3], 10, 64)
		if err != nil || revision <= 0 {
			return nil
		}
	}
	episode, err := a.getHomeReviewEpisode(ctx, userID, id)
	if err != nil {
		return sendText(ctx, bot, userID, tgfmt.Escape(resources.HomeReviewUnavailable), nil, true)
	}
	cardHasPhoto := len(m.Photo) > 0
	if action == "open" {
		a.clearHomeReviewDraft(ctx, userID, 0)
		return a.sendHomeReviewCard(ctx, bot, userID, episode, true)
	}
	if episode.GetRevision() != revision {
		return a.refreshStaleHomeReview(ctx, bot, userID, m.MessageID, cardHasPhoto, episode)
	}
	if action == "time" {
		return a.promptHomeReviewTime(ctx, bot, userID, m.MessageID, cardHasPhoto, episode)
	}

	var exitAt *timestamppb.Timestamp
	if action == "away" && episode.GetDecision() == "away" {
		exitAt = episode.GetExitAt()
	}
	saved, err := a.updateHomeReviewEpisode(ctx, userID, &loc.UpdateHomeReviewEpisodeRequest{
		EpisodeId: id, Decision: action, ExitAt: exitAt, ExpectedRevision: revision,
	})
	if err != nil {
		return a.homeReviewMutationError(ctx, bot, userID, id, m.MessageID, cardHasPhoto, err)
	}
	a.clearHomeReviewDraft(ctx, userID, id)
	return a.showSavedHomeReview(ctx, bot, userID, m.MessageID, cardHasPhoto, saved)
}

func (a *App) getHomeReviewEpisode(ctx context.Context, userID, id int64) (*loc.HomeReviewEpisode, error) {
	out, err := a.Geo.GetHomeReviewEpisode(ctx, &pb.GetHomeReviewEpisodeRequest{
		UserId: userID, Request: &loc.GetHomeReviewEpisodeRequest{EpisodeId: id},
	})
	if err != nil {
		return nil, err
	}
	if e := out.GetEpisode(); e.GetId() == id && e.GetStartedAt() != nil {
		return e, nil
	}
	return nil, status.Error(codes.NotFound, "GPS episode missing")
}

func (a *App) updateHomeReviewEpisode(ctx context.Context, userID int64, req *loc.UpdateHomeReviewEpisodeRequest) (*loc.HomeReviewEpisode, error) {
	out, err := a.Geo.UpdateHomeReviewEpisode(ctx, &pb.UpdateHomeReviewEpisodeRequest{UserId: userID, Request: req})
	if err != nil {
		return nil, err
	}
	if e := out.GetEpisode(); e.GetId() == req.GetEpisodeId() && e.GetStartedAt() != nil {
		return e, nil
	}
	return nil, status.Error(codes.NotFound, "GPS episode missing")
}

func (a *App) homeReviewCaption(e *loc.HomeReviewEpisode) string {
	local := func(value *timestamppb.Timestamp) string {
		if value == nil {
			return ""
		}
		return timeutil.FormatLocalTime(value.AsTime(), a.Cfg.TimezoneOffsetHours)
	}
	start, through := local(e.GetStartedAt()), local(e.GetObservedThrough())
	if through == "" {
		through = start
	}
	var answeredThrough string
	if end := e.GetDecidedThrough(); end != nil && e.GetDecision() == "home" &&
		e.GetObservedThrough().AsTime().After(end.AsTime()) {
		answeredThrough = end.AsTime().In(timeutil.FixedZone(a.Cfg.TimezoneOffsetHours)).Format("02.01 15:04:05")
	}
	return resources.HomeReviewCaption(start, through, e.GetDecision(), local(e.GetExitAt()), answeredThrough)
}

func (a *App) sendHomeReviewCard(ctx context.Context, bot *telego.Bot, userID int64, e *loc.HomeReviewEpisode, silent bool) error {
	if !a.authorized(userID) || e.GetId() <= 0 || e.GetRevision() <= 0 || e.GetStartedAt() == nil {
		return errors.New("invalid GPS review card")
	}
	caption := a.homeReviewCaption(e)
	keyboard := tgkeyboards.HomeReviewEpisode(e)
	preview, err := homeReviewRoutePNG(e)
	if err != nil {
		return sendText(ctx, bot, userID, tgfmt.Escape(caption+"\n\n"+resources.HomeReviewNoMap), keyboard, silent)
	}
	_, err = bot.SendPhoto(ctx, &telego.SendPhotoParams{
		ChatID: tu.ID(userID), Photo: tu.FileFromBytes(preview, "route.png"),
		Caption:   tgfmt.Escape(caption + "\n\n" + resources.HomeReviewMapLegend).String(),
		ParseMode: "HTML", ReplyMarkup: keyboard, DisableNotification: silent, ProtectContent: true,
	})
	return err
}

func (a *App) editHomeReviewCard(ctx context.Context, bot *telego.Bot, userID int64, messageID int, photo bool, e *loc.HomeReviewEpisode) error {
	text, keyboard := a.homeReviewCaption(e), tgkeyboards.HomeReviewEpisode(e)
	if !photo {
		return editText(ctx, bot, userID, messageID, tgfmt.Escape(text+"\n\n"+resources.HomeReviewNoMap), keyboard)
	}
	_, err := bot.EditMessageCaption(ctx, &telego.EditMessageCaptionParams{
		ChatID: tu.ID(userID), MessageID: messageID,
		Caption: tgfmt.Escape(text + "\n\n" + resources.HomeReviewMapLegend).String(), ParseMode: "HTML", ReplyMarkup: keyboard,
	})
	if err != nil && strings.Contains(err.Error(), "message is not modified") {
		return nil
	}
	return err
}

func (a *App) showSavedHomeReview(ctx context.Context, bot *telego.Bot, userID int64, messageID int, photo bool, e *loc.HomeReviewEpisode) error {
	if err := a.editHomeReviewCard(ctx, bot, userID, messageID, photo, e); err != nil {
		// The answer is committed even if the original Telegram message is unavailable.
		return sendText(ctx, bot, userID, tgfmt.Escape(resources.HomeReviewSaved), tgkeyboards.OpenHomeReviewEpisode(e.GetId()), true)
	}
	return nil
}

func (a *App) refreshStaleHomeReview(ctx context.Context, bot *telego.Bot, userID int64, messageID int, photo bool, e *loc.HomeReviewEpisode) error {
	_ = a.editHomeReviewCard(ctx, bot, userID, messageID, photo, e)
	return sendText(ctx, bot, userID, tgfmt.Escape(resources.HomeReviewStale), tgkeyboards.OpenHomeReviewEpisode(e.GetId()), true)
}

func (a *App) homeReviewMutationError(ctx context.Context, bot *telego.Bot, userID, id int64, cardID int, photo bool, err error) error {
	switch status.Code(err) {
	case codes.Aborted, codes.FailedPrecondition:
		if episode, fetchErr := a.getHomeReviewEpisode(ctx, userID, id); fetchErr == nil {
			a.clearHomeReviewDraft(ctx, userID, id)
			return a.refreshStaleHomeReview(ctx, bot, userID, cardID, photo, episode)
		}
	case codes.InvalidArgument, codes.OutOfRange:
		return sendText(ctx, bot, userID, tgfmt.Escape(resources.HomeReviewOutsidePeriod), nil, true)
	}
	return sendText(ctx, bot, userID, tgfmt.Escape(resources.HomeReviewUnavailable), tgkeyboards.OpenHomeReviewEpisode(id), true)
}

func (a *App) promptHomeReviewTime(ctx context.Context, bot *telego.Bot, userID int64, cardID int, photo bool, e *loc.HomeReviewEpisode) error {
	zone := timeutil.FixedZone(a.Cfg.TimezoneOffsetHours)
	at := e.GetStartedAt().AsTime().In(zone)
	day := at.Format(homeReviewDate)
	const preciseTime = homeReviewDate + " 15:04:05"
	earliest, latest := at, at
	if e.GetAnchorAt() != nil {
		earliest = e.GetAnchorAt().AsTime().In(zone)
	}
	if e.GetObservedThrough() != nil {
		latest = e.GetObservedThrough().AsTime().In(zone)
	}
	prompt, err := bot.SendMessage(ctx, &telego.SendMessageParams{
		ChatID: tu.ID(userID), Text: resources.HomeReviewTimePrompt(day, earliest.Format(preciseTime), latest.Format(preciseTime)),
		ReplyMarkup:         &telego.ForceReply{ForceReply: true, InputFieldPlaceholder: at.Format("15:04")},
		DisableNotification: true,
		ReplyParameters:     &telego.ReplyParameters{MessageID: cardID, AllowSendingWithoutReply: true},
	})
	if err != nil {
		return err
	}
	return a.State.UpdateContext(ctx, userID, func(u *tgstates.UserContext) {
		u.State = tgstates.StateHomeReviewTime
		u.HomeReviewDraft = tgstates.HomeReviewDraft{
			EpisodeID: e.GetId(), Revision: e.GetRevision(), Day: day,
			PromptMessageID: prompt.MessageID, CardMessageID: cardID, CardHasPhoto: photo,
		}
	})
}

func parseHomeReviewTime(text, localDay string, zone *time.Location) (time.Time, error) {
	text = strings.TrimSpace(text)
	if !strings.Contains(text, ".") {
		text = localDay + " " + text
	}
	layout := homeReviewDate + " 15:04"
	if strings.Count(text, ":") == 2 {
		layout += ":05"
	}
	return time.ParseInLocation(layout, text, zone)
}

func homeReviewStateText(a *App, ctx context.Context, bot *telego.Bot, update *telego.Update, _, userID int64, text string, uc *tgstates.UserContext) {
	m, draft := update.Message, uc.HomeReviewDraft
	if m == nil || !a.authorized(userID) || !homeReviewPrivate(m.Chat, userID) || a.Geo == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, homeReviewTimeout)
	defer cancel()
	if draft.EpisodeID <= 0 || m.ReplyToMessage == nil || m.ReplyToMessage.MessageID != draft.PromptMessageID {
		_ = sendText(ctx, bot, userID, tgfmt.Escape(resources.HomeReviewInvalidTime), nil, true)
		return
	}
	exitAt, err := parseHomeReviewTime(text, draft.Day, timeutil.FixedZone(a.Cfg.TimezoneOffsetHours))
	if err != nil {
		_ = sendText(ctx, bot, userID, tgfmt.Escape(resources.HomeReviewInvalidTime), nil, true)
		return
	}
	saved, err := a.updateHomeReviewEpisode(ctx, userID, &loc.UpdateHomeReviewEpisodeRequest{
		EpisodeId: draft.EpisodeID, Decision: "away", ExitAt: timestamppb.New(exitAt), ExpectedRevision: draft.Revision,
	})
	if err != nil {
		_ = a.homeReviewMutationError(ctx, bot, userID, draft.EpisodeID, draft.CardMessageID, draft.CardHasPhoto, err)
		return
	}
	a.clearHomeReviewDraft(ctx, userID, draft.EpisodeID)
	_ = a.showSavedHomeReview(ctx, bot, userID, draft.CardMessageID, draft.CardHasPhoto, saved)
}

func (a *App) clearHomeReviewDraft(ctx context.Context, userID, episodeID int64) {
	a.updateState(ctx, userID, func(u *tgstates.UserContext) {
		if u.State == tgstates.StateHomeReviewTime && (episodeID == 0 || episodeID == u.HomeReviewDraft.EpisodeID) {
			u.State = tgstates.StateIdle
			u.HomeReviewDraft = tgstates.HomeReviewDraft{}
		}
	})
}
