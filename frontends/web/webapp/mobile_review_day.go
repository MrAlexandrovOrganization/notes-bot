package webapp

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"
	"notes-bot/internal/diaryreview"
	"notes-bot/internal/diarytext"
)

type dayAnswer struct {
	State   string   `json:"state"`
	Key     string   `json:"key"`
	Values  []string `json:"values"`
	Options []string `json:"options"`
}

type dayReview struct {
	Date      string    `json:"date"`
	Revision  string    `json:"revision"`
	People    dayAnswer `json:"people"`
	Places    dayAnswer `json:"places"`
	Directory []string  `json:"directory"`
}

func answerState(action diaryreview.Action) string {
	switch {
	case action.Deferred:
		return "later"
	case action.Op != "answer":
		return "empty"
	case action.Value == "none", action.Value == "unknown":
		return action.Value
	default:
		return "selected"
	}
}

func dayField(action diaryreview.Action, hints diarytext.Hints) (dayAnswer, error) {
	field := dayAnswer{State: answerState(action), Key: action.Key, Values: []string{}, Options: append([]string{}, hints.Values...)}
	if field.State == "selected" {
		if err := json.Unmarshal([]byte(action.Value), &field.Values); err != nil {
			return dayAnswer{}, err
		}
	}
	return field, nil
}

func parseReviewDate(date string) (time.Time, bool) {
	d, err := time.Parse(reviewDate, date)
	return d, err == nil && d.Year() > 0 && d.Format(reviewDate) == date
}

// A day can be marked before the first journal entry. This never creates a file.
func (a *App) editableDay(ctx context.Context, date string) (string, error) {
	d, ok := parseReviewDate(date)
	if !ok {
		return "", diaryreview.ErrInvalid
	}
	today, err := a.reviewToday(ctx)
	if err != nil {
		return "", err
	}
	if d.After(today) {
		return "", diaryreview.ErrInvalid
	}
	return a.reviewContent(ctx, date)
}

func (a *App) loadDayReview(ctx context.Context, date string) (dayReview, error) {
	content, err := a.editableDay(ctx, date)
	if err != nil {
		return dayReview{}, err
	}
	daily, err := a.Review.Daily(ctx, []string{date})
	if err != nil {
		return dayReview{}, err
	}
	catalog := a.dayPeople(ctx)
	directory := append([]string{}, catalog.Names...)
	index := peopleIndex(catalog)
	people, err := dayField(daily[date][diaryreview.KindPeople], index.People(content))
	if err != nil {
		return dayReview{}, err
	}
	people.Values = catalog.Display(people.Key, people.Values)
	places, err := dayField(daily[date][diaryreview.KindPlaces], index.Places(content))
	if err != nil {
		return dayReview{}, err
	}
	// Suggestions are optional. A slow history lookup must not block editing.
	historyCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if history, err := a.Review.PlaceHistory(historyCtx, date); err == nil {
		places.Options = diarytext.RankPlaces(content, places.Options, history)
	}
	return dayReview{Date: date, Revision: diarytext.Digest(content), Directory: directory, People: people, Places: places}, nil
}

func (a *App) mobileReviewDay(w http.ResponseWriter, r *http.Request) {
	if a.Review == nil {
		mobileError(w, 503)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	day, err := a.loadDayReview(ctx, r.URL.Query().Get("date"))
	if err != nil {
		reviewResult(w, err)
		return
	}
	mobileJSON(w, 200, day)
}

type editDayRequest struct {
	Key      string  `json:"key"`
	Date     string  `json:"date"`
	Revision string  `json:"revision"`
	Kind     string  `json:"kind"`
	Expected string  `json:"expected"`
	Value    *string `json:"value"`
}

func (a *App) editDayReview(ctx context.Context, req editDayRequest) error {
	if req.Value == nil || req.Kind == "" {
		return diaryreview.ErrInvalid
	}
	action := diaryreview.Action{
		Key: req.Key, Date: req.Date, Revision: req.Revision, ID: dailyCardID(req.Kind, req.Date, req.Revision),
		Kind: req.Kind, Op: "answer", Value: *req.Value,
	}
	if action.Value == "" {
		action.Op, action.Target = "undo", req.Expected
	}
	if err := diaryreview.Validate(action); err != nil {
		return err
	}
	if action.Op == "undo" {
		// The decision may predate the current source revision. Bind its undo
		// to the original card, also for a retry following a lost response.
		daily, err := a.Review.Daily(ctx, []string{req.Date})
		if err != nil {
			return err
		}
		last := daily[req.Date][req.Kind]
		if last.Key != req.Expected && last.Key != req.Key {
			return diaryreview.ErrConflict
		}
		action.ID, action.Revision = last.ID, last.Revision
	}
	if done, err := a.Review.Replay(ctx, action); err != nil || done {
		return err
	}
	content, err := a.editableDay(ctx, req.Date)
	if err != nil {
		return err
	}
	if diarytext.Digest(content) != req.Revision {
		return diaryreview.ErrConflict
	}
	return a.afterDiary(ctx, action, a.Review.EditDay(ctx, action, req.Expected))
}

func (a *App) mobileEditReviewDay(w http.ResponseWriter, r *http.Request) {
	var req editDayRequest
	if !mobileDecode(w, r, &req) {
		return
	}
	if a.Review == nil {
		mobileError(w, 503)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	reviewResult(w, a.editDayReview(ctx, req))
}

type dayProgress struct {
	Date   string `json:"date"`
	People string `json:"people"`
	Places string `json:"places"`
}

type reviewProgressPage struct {
	Days   []dayProgress `json:"days"`
	More   bool          `json:"more"`
	Cursor string        `json:"cursor"`
}

const progressBatchSize = 48

// Match the queue's source and eligibility, including legacy and task-only
// files. Bound Core fan-out and never return diary text or names in progress.
func (a *App) reviewProgress(ctx context.Context, cursor string) (reviewProgressPage, error) {
	page := reviewProgressPage{Days: []dayProgress{}}
	before, err := a.reviewToday(ctx)
	if err != nil {
		return page, err
	}
	if cursor != "" {
		d, ok := parseReviewDate(cursor)
		if !ok || !d.Before(before) {
			return page, diaryreview.ErrInvalid
		}
		before = d
	}
	dates, err := a.Core.GetExistingDates(ctx)
	if err != nil {
		return page, err
	}
	var days []time.Time
	for _, date := range dates {
		if d, ok := parseReviewDate(date); ok && d.Before(before) {
			days = append(days, d)
		}
	}
	slices.SortFunc(days, func(a, b time.Time) int { return b.Compare(a) })
	days = slices.Compact(days)
	if len(days) > progressBatchSize {
		days = days[:progressBatchSize]
		page.More, page.Cursor = true, days[len(days)-1].Format(reviewDate)
	}
	group, readCtx := errgroup.WithContext(ctx)
	group.SetLimit(4)
	valid := make([]string, len(days))
	for i, d := range days {
		group.Go(func() error {
			date := d.Format(reviewDate)
			content, err := a.reviewContent(readCtx, date)
			if err == nil && strings.TrimSpace(content) != "" {
				valid[i] = date
			}
			return err
		})
	}
	if err := group.Wait(); err != nil {
		return page, err
	}
	valid = slices.DeleteFunc(valid, func(s string) bool { return s == "" })
	daily, err := a.Review.Daily(ctx, valid)
	if err != nil {
		return page, err
	}
	for _, date := range valid {
		actions := daily[date]
		page.Days = append(page.Days, dayProgress{Date: date, People: answerState(actions[diaryreview.KindPeople]), Places: answerState(actions[diaryreview.KindPlaces])})
	}
	return page, nil
}

func (a *App) mobileReviewProgress(w http.ResponseWriter, r *http.Request) {
	if a.Review == nil {
		mobileError(w, 503)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	page, err := a.reviewProgress(ctx, r.URL.Query().Get("cursor"))
	if err != nil {
		reviewResult(w, err)
		return
	}
	mobileJSON(w, 200, page)
}
