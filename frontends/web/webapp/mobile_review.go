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
	PlaceHistory(context.Context, string) ([]diarytext.PlaceStat, error)
	Daily(context.Context, []string) (map[string]map[string]diaryreview.Action, error)
	EditDay(context.Context, diaryreview.Action, string) error
	Blocked(context.Context, []string) (map[string]bool, error)
	BindDayUndo(context.Context, diaryreview.Action) (diaryreview.Action, error)
	Replay(context.Context, diaryreview.Action) (bool, error)
	Apply(context.Context, diaryreview.Action) error
}

type reviewCard struct {
	ID       string   `json:"id"`
	Date     string   `json:"date"`
	Revision string   `json:"revision"`
	Excerpt  string   `json:"excerpt"`
	Kind     string   `json:"kind,omitempty"`
	Options  []string `json:"options,omitempty"`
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

// Clients without a selector only understand hashtag actions.
const (
	reviewTags = "tags"
	reviewAll  = "all"
)

type reviewSelection struct {
	kinds  string
	people diarytext.PeopleIndex
}

func (a *App) reviewDirectory(ctx context.Context) []string {
	// Missing directory or unavailable suggestions must not prevent manual entry.
	entries, err := a.Core.ListDirectory(ctx, "Tags/People")
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir && strings.HasSuffix(entry.Name, ".md") {
			names = append(names, strings.TrimSuffix(entry.Name, ".md"))
		}
	}
	return diarytext.Directory(names)
}

func (a *App) reviewContent(ctx context.Context, date string) (string, error) {
	core, ok := a.Core.(clients.NoteEditService)
	if !ok {
		return "", errors.New("note editor unavailable")
	}
	note, err := core.ReadNoteEdit(ctx, &pb.NoteEditTarget{Target: &pb.NoteEditTarget_Date{Date: date}})
	if status.Code(err) == codes.NotFound || status.Code(err) == codes.FailedPrecondition {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if note == nil || len(note.Content) > 512<<10 || strings.HasPrefix(note.Revision, "missing:") {
		return "", nil
	}
	return note.Content, nil
}

func dailyCardID(kind, date, revision string) string {
	return diarytext.Digest(kind + "\x00" + date + "\x00" + revision)
}

func (a *App) reviewDay(ctx context.Context, date string, selection reviewSelection) ([]reviewCard, error) {
	content, err := a.reviewContent(ctx, date)
	if err != nil {
		return nil, err
	}
	revision := diarytext.Digest(content)
	var cards []reviewCard
	if selection.kinds == reviewAll || selection.kinds == reviewTags || selection.kinds == "" {
		for _, p := range diarytext.Paragraphs(content) {
			cards = append(cards, reviewCard{ID: diarytext.Digest(date + "\x00" + p.Text), Date: date, Revision: revision, Excerpt: p.Text})
		}
	}
	// The ID pins the source shown to the user. Saved answers follow the date.
	if strings.TrimSpace(content) != "" {
		for _, kind := range []string{diaryreview.KindPeople, diaryreview.KindPlaces} {
			if selection.kinds != reviewAll && selection.kinds != kind {
				continue
			}
			var hints diarytext.Hints
			if kind == diaryreview.KindPeople {
				hints = selection.people.People(content)
			} else {
				hints = selection.people.Places(content)
			}
			cards = append(cards, reviewCard{
				ID: dailyCardID(kind, date, revision), Date: date, Revision: revision,
				Excerpt: diarytext.Excerpt(content, hints.Focus), Kind: kind, Options: hints.Values,
			})
		}
	}
	return cards, nil
}

func completedDay(date string, today time.Time) bool {
	d, ok := parseReviewDate(date)
	return ok && d.Before(today)
}

func (a *App) reviewToday(ctx context.Context) (time.Time, error) {
	s, err := a.Core.GetTodayDate(ctx)
	if err != nil {
		return time.Time{}, err
	}
	return time.Parse(reviewDate, s)
}

func (a *App) reviewBatch(ctx context.Context, cursor reviewCursor, limit int, kinds string) (reviewPage, error) {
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
	selection := reviewSelection{kinds: kinds}
	const batchSize = 12
	var daily map[string]map[string]diaryreview.Action
	if len(ranks) > 0 && kinds != reviewTags && kinds != "" {
		selection.people = peopleIndex(a.dayPeople(ctx))
		var batch []string
		for _, rank := range ranks[:min(batchSize, len(ranks))] {
			batch = append(batch, byRank[rank])
		}
		daily, err = a.Review.Daily(ctx, batch)
		if err != nil {
			return page, err
		}
	}
	// Bound the number of Core reads per page, including empty or fully tagged dates.
	for i, rank := range ranks {
		if i == batchSize {
			page.More = true
			page.Cursor = cursor.seed + ":" + ranks[i-1] + ":"
			return page, nil
		}
		cards, err := a.reviewDay(ctx, byRank[rank], selection)
		if err != nil {
			return page, err
		}
		if len(cards) == 0 {
			continue
		}
		ids := make([]string, 0, len(cards))
		order := make(map[string]string, len(cards))
		for _, c := range cards {
			if c.Kind == "" {
				ids = append(ids, c.ID)
			}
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
			if decision := daily[c.Date][c.Kind]; decision.Op == "answer" || decision.Deferred {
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
	kinds := q.Get("kinds")
	switch kinds {
	case "":
		kinds = reviewTags
	case reviewTags, reviewAll, diaryreview.KindPeople, diaryreview.KindPlaces:
	default:
		mobileError(w, 400)
		return
	}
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
	page, err := a.reviewBatch(ctx, cursor, limit, kinds)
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
		cards, err := a.reviewDay(ctx, action.Date, reviewSelection{kinds: action.Kind})
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(cards, func(c reviewCard) bool {
			return c.ID == action.ID && c.Revision == action.Revision && c.Kind == action.Kind
		}) {
			return diaryreview.ErrConflict
		}
	}
	return a.afterDiary(ctx, action, a.Review.Apply(ctx, action))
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
	reviewResult(w, a.applyReview(ctx, action))
}

func reviewResult(w http.ResponseWriter, err error) {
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
