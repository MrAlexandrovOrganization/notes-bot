package webapp

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"notes-bot/frontends/telegram/clients"
	"notes-bot/internal/diaryreview"
	"notes-bot/internal/diarytext"
	pb "notes-bot/proto/notes"
)

type diaryReviewStore interface {
	Blocked(context.Context, []string) (map[string]bool, error)
	Replay(context.Context, diaryreview.Action) (bool, error)
	Apply(context.Context, diaryreview.Action) error
}

type reviewCard struct {
	ID       string `json:"id"`
	Date     string `json:"date"`
	Revision string `json:"revision"`
	Excerpt  string `json:"excerpt"`
}

type reviewPage struct {
	Cards  []reviewCard `json:"cards"`
	More   bool         `json:"more"`
	Cursor string       `json:"cursor"`
}

const reviewDate = "02-Jan-2006"

// Keyset pagination stays stable when earlier answers disappear or new dates
// arrive. Only fully authorized diary data can be selected by a cursor.
type reviewCursor struct{ seed, day, paragraph string }

var reviewPosition = regexp.MustCompile(`^[a-f0-9]{64}:[a-f0-9]{64}:[a-f0-9]{0,64}$`)

func parseReviewCursor(s string) (reviewCursor, bool) {
	if s == "" {
		return reviewCursor{seed: diarytext.Digest(uuid.NewString())}, true
	}
	if !reviewPosition.MatchString(s) {
		return reviewCursor{}, false
	}
	v := strings.Split(s, ":")
	return reviewCursor{v[0], v[1], v[2]}, len(v[2]) == 0 || len(v[2]) == 64
}

func (a *App) reviewDay(ctx context.Context, date string) ([]reviewCard, error) {
	core, ok := a.Core.(clients.NoteEditService)
	if !ok {
		return nil, errors.New("note editor unavailable")
	}
	note, err := core.ReadNoteEdit(ctx, &pb.NoteEditTarget{Target: &pb.NoteEditTarget_Date{Date: date}})
	if status.Code(err) == codes.NotFound || status.Code(err) == codes.FailedPrecondition {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if note == nil || len(note.Content) > 512<<10 || strings.HasPrefix(note.Revision, "missing:") {
		return nil, nil
	}
	revision := diarytext.Digest(note.Content)
	var cards []reviewCard
	for _, p := range diarytext.Paragraphs(note.Content) {
		cards = append(cards, reviewCard{diarytext.Digest(date + "\x00" + p.Text), date, revision, p.Text})
	}
	return cards, nil
}

func completedDay(date string, today time.Time) bool {
	d, err := time.Parse(reviewDate, date)
	return err == nil && d.Format(reviewDate) == date && d.Before(today)
}

func (a *App) reviewToday(ctx context.Context) (time.Time, error) {
	s, err := a.Core.GetTodayDate(ctx)
	if err != nil {
		return time.Time{}, err
	}
	return time.Parse(reviewDate, s)
}

func (a *App) reviewBatch(ctx context.Context, cursor reviewCursor, limit int) (reviewPage, error) {
	page := reviewPage{Cards: []reviewCard{}}
	today, err := a.reviewToday(ctx)
	if err != nil {
		return page, err
	}
	dates, err := a.Core.GetExistingDates(ctx)
	if err != nil {
		return page, err
	}
	byRank := make(map[string]string)
	var ranks []string
	for _, date := range dates {
		if !completedDay(date, today) {
			continue
		}
		rank := diarytext.Digest(cursor.seed + date)
		if rank < cursor.day || rank == cursor.day && cursor.paragraph == "" || byRank[rank] != "" {
			continue
		}
		byRank[rank] = date
		ranks = append(ranks, rank)
	}
	slices.Sort(ranks)
	// Bound the number of Core reads per page, including empty or fully tagged dates.
	for i, rank := range ranks {
		if i == 12 {
			page.More = true
			page.Cursor = cursor.seed + ":" + ranks[i-1] + ":"
			return page, nil
		}
		cards, err := a.reviewDay(ctx, byRank[rank])
		if err != nil {
			return page, err
		}
		if len(cards) == 0 {
			continue
		}
		ids := make([]string, 0, len(cards))
		order := make(map[string]string, len(cards))
		for _, c := range cards {
			ids = append(ids, c.ID)
			order[c.ID] = diarytext.Digest(cursor.seed + c.ID)
		}
		blocked, err := a.Review.Blocked(ctx, ids)
		if err != nil {
			return page, err
		}
		slices.SortFunc(cards, func(x, y reviewCard) int { return strings.Compare(order[x.ID], order[y.ID]) })
		for j, c := range cards {
			if rank == cursor.day && order[c.ID] <= cursor.paragraph || blocked[c.ID] {
				continue
			}
			page.Cards = append(page.Cards, c)
			if len(page.Cards) == limit {
				page.More = j+1 < len(cards) || i+1 < len(ranks)
				if page.More {
					page.Cursor = cursor.seed + ":" + rank + ":"
					if j+1 < len(cards) {
						page.Cursor += order[c.ID]
					}
				}
				return page, nil
			}
		}
	}
	return page, nil
}

func (a *App) mobileReviewCards(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 31
	var err error
	if q.Has("limit") {
		limit, err = strconv.Atoi(q.Get("limit"))
	}
	cursor, ok := parseReviewCursor(q.Get("cursor"))
	if !ok || err != nil || limit < 1 || limit > 101 {
		mobileError(w, 400)
		return
	}
	if a.Review == nil {
		mobileError(w, 503)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	page, err := a.reviewBatch(ctx, cursor, limit)
	if err != nil {
		mobileError(w, 503)
		return
	}
	mobileJSON(w, 200, page)
}

func (a *App) applyReview(ctx context.Context, action diaryreview.Action) error {
	if err := diaryreview.Validate(action); err != nil {
		return err
	}
	// A lost ACK is still a success if the source changed after the first commit.
	if done, err := a.Review.Replay(ctx, action); err != nil || done {
		return err
	}
	if action.Op != "undo" {
		today, err := a.reviewToday(ctx)
		if err != nil {
			return err
		}
		if !completedDay(action.Date, today) {
			return diaryreview.ErrConflict
		}
		cards, err := a.reviewDay(ctx, action.Date)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(cards, func(c reviewCard) bool { return c.ID == action.ID && c.Revision == action.Revision }) {
			return diaryreview.ErrConflict
		}
	}
	return a.Review.Apply(ctx, action)
}

func (a *App) mobileReviewAction(w http.ResponseWriter, r *http.Request) {
	var action diaryreview.Action
	if !mobileDecode(w, r, &action) {
		return
	}
	if a.Review == nil {
		mobileError(w, 503)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	err := a.applyReview(ctx, action)
	switch {
	case err == nil:
		mobileJSON(w, 200, map[string]bool{"stored": true})
	case errors.Is(err, diaryreview.ErrConflict):
		mobileError(w, 409)
	case errors.Is(err, diaryreview.ErrInvalid):
		mobileError(w, 400)
	default:
		mobileError(w, 503)
	}
}
