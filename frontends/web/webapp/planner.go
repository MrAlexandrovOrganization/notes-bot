package webapp

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"notes-bot/frontends/telegram/clients"
	"notes-bot/frontends/web/views"
	"notes-bot/internal/timeutil"
	notes "notes-bot/proto/notes"
	pb "notes-bot/proto/notifications"
)

type calendarClient interface {
	ListCalendarEvents(context.Context, *pb.ListCalendarEventsRequest, ...grpc.CallOption) (*pb.ListCalendarEventsResponse, error)
	SaveCalendarEvent(context.Context, *pb.SaveCalendarEventRequest, ...grpc.CallOption) (*pb.CalendarEvent, error)
	DeleteCalendarEvent(context.Context, *pb.DeleteCalendarEventRequest, ...grpc.CallOption) (*pb.SuccessResponse, error)
}

type plannerTask struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Date  string `json:"date"`
	Index int    `json:"index"`
}

type plannerEvent struct {
	ID         string `json:"id"`
	Version    int64  `json:"version"`
	Title      string `json:"title"`
	Start      int64  `json:"start_unix"`
	End        int64  `json:"end_unix"`
	Category   string `json:"category"`
	TaskID     string `json:"task_id"`
	TaskDate   string `json:"task_date"`
	Reminder   int32  `json:"reminder_minutes"`
	TaskIndex  *int   `json:"task_index,omitempty"`
	TaskTitle  string `json:"task_title,omitempty"`
	CreateTask bool   `json:"create_task,omitempty"`
}

func plannerItem(e *pb.CalendarEvent) plannerEvent {
	return plannerEvent{ID: e.Id, Version: e.Version, Title: e.Title, Start: e.StartUnix, End: e.EndUnix, Category: e.Category, TaskID: e.TaskId, TaskDate: e.TaskDate, Reminder: e.ReminderMinutes}
}

func (a *App) registerPlannerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /automations/planner", a.handlePlanner)
	mux.HandleFunc("GET /automations/planner/data", a.plannerData)
	mux.HandleFunc("POST /automations/planner/save", a.plannerSave)
	mux.HandleFunc("POST /automations/planner/delete", a.plannerDelete)
}

func (a *App) handlePlanner(w http.ResponseWriter, r *http.Request) {
	today, _ := time.Parse(automationNotesDate, timeutil.TodayDate(a.Cfg.TimezoneOffsetHours, a.Cfg.DayStartHour))
	a.render(w, r, views.Planner(today.Format(time.DateOnly)))
}

func plannerError(w http.ResponseWriter, err error) {
	code, message := http.StatusServiceUnavailable, views.PlannerUnavailable
	switch status.Code(err) {
	case codes.InvalidArgument:
		code, message = http.StatusBadRequest, views.PlannerInvalid
	case codes.Aborted, codes.NotFound, codes.AlreadyExists:
		code, message = http.StatusConflict, views.PlannerChanged
	}
	mobileJSON(w, code, map[string]string{"error": message})
}

type plannerHistory interface {
	CompletedTasks(context.Context, string, string) ([]clients.CompletedTask, error)
}

type plannerAlarm struct {
	ID      int64  `json:"reminder_id"`
	Title   string `json:"title"`
	Fire    int64  `json:"fire_unix"`
	Task    bool   `json:"create_task"`
	Fired   bool   `json:"fired"`
	EventID string `json:"event_id"`
}

// Calendar days start at civil midnight even when today's diary changes later.
func plannerWindow(day time.Time, view string, offset int) (time.Time, time.Time, bool) {
	start := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, timeutil.FixedZone(offset))
	monday := func(d time.Time) time.Time { return d.AddDate(0, 0, -((int(d.Weekday()) + 6) % 7)) }
	switch view {
	case "", "day":
		return start, start.AddDate(0, 0, 1), true
	case "week":
		start = monday(start)
		return start, start.AddDate(0, 0, 7), true
	case "month":
		first := start.AddDate(0, 0, 1-start.Day())
		last := first.AddDate(0, 1, -1)
		return monday(first), monday(last).AddDate(0, 0, 7), true
	default:
		return time.Time{}, time.Time{}, false
	}
}

func (a *App) plannerData(w http.ResponseWriter, r *http.Request) {
	today := timeutil.LocalNow(a.Cfg.TimezoneOffsetHours).Format(time.DateOnly)
	date := r.URL.Query().Get("date")
	if date == "" {
		date = today
	}
	day, ok := parseAutomationDate(date)
	if !ok {
		plannerError(w, status.Error(codes.InvalidArgument, "date"))
		return
	}
	from, until, ok := plannerWindow(day, r.URL.Query().Get("view"), a.Cfg.TimezoneOffsetHours)
	if !ok || from.Unix() < 0 || until.Year() > 9999 {
		plannerError(w, status.Error(codes.InvalidArgument, "window"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	g, ctx := errgroup.WithContext(ctx)
	var list *pb.ListCalendarEventsResponse
	var items []*clients.Task
	key := day.Format(automationNotesDate)
	g.Go(func() error {
		var err error
		list, err = a.Calendar.ListCalendarEvents(ctx, &pb.ListCalendarEventsRequest{UserId: a.Cfg.RootID, FromUnix: from.Unix(), UntilUnix: until.Unix()})
		return err
	})
	g.Go(func() error {
		var err error
		items, err = a.Core.GetTasks(ctx, key)
		return err
	})
	noteDays := []string{}
	if r.URL.Query().Get("view") == "month" {
		g.Go(func() error {
			dates, err := a.Core.GetExistingDates(ctx)
			if err != nil {
				return nil // Missing markers should not block calendar navigation.
			}
			start, end := from.Format(time.DateOnly), until.Format(time.DateOnly)
			for _, raw := range dates {
				d, err := time.Parse(automationNotesDate, raw)
				if key := d.Format(time.DateOnly); err == nil && key >= start && key < end {
					noteDays = append(noteDays, key)
				}
			}
			return nil
		})
	}
	completed := []clients.CompletedTask{}
	unavailable := false
	if from.Format(time.DateOnly) <= today {
		g.Go(func() error {
			history, ok := a.Search.(plannerHistory)
			if !ok {
				unavailable = true
				return nil
			}
			historyCtx, stop := context.WithTimeout(ctx, 2*time.Second)
			defer stop()
			records, err := history.CompletedTasks(historyCtx, from.Format(time.DateOnly), until.Format(time.DateOnly))
			if err != nil {
				unavailable = true
				return nil
			}
			completed = append(completed, records...)
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		plannerError(w, err)
		return
	}
	alarms := make([]plannerAlarm, 0, len(list.Alarms))
	for _, alarm := range list.Alarms {
		alarms = append(alarms, plannerAlarm{ID: alarm.ReminderId, Title: alarm.Title, Fire: alarm.FireUnix, Task: alarm.CreateTask, Fired: alarm.Fired, EventID: alarm.EventId})
	}
	events := make([]plannerEvent, 0, len(list.Events))
	for _, e := range list.Events {
		events = append(events, plannerItem(e))
	}
	tasks := make([]plannerTask, 0, len(items))
	for _, t := range items {
		if t.State == notes.TaskState_TASK_STATE_PENDING {
			tasks = append(tasks, plannerTask{ID: t.ID, Title: t.Text, Index: t.Index, Date: key})
		}
	}
	mobileJSON(w, 200, map[string]any{"note_days": noteDays, "today": today, "offset": a.Cfg.TimezoneOffsetHours, "events": events, "tasks": tasks, "alarms": alarms, "completed": completed, "history_unavailable": unavailable})
}

func readPlannerInput(w http.ResponseWriter, r *http.Request, input any) bool {
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	d.DisallowUnknownFields()
	if media != "application/json" || d.Decode(input) != nil || d.Decode(new(any)) != io.EOF {
		plannerError(w, status.Error(codes.InvalidArgument, "input"))
		return false
	}
	return true
}

func (a *App) plannerSave(w http.ResponseWriter, r *http.Request) {
	e := plannerEvent{Reminder: -1}
	if !readPlannerInput(w, r, &e) {
		return
	}
	if e.CreateTask && (e.TaskID != "" || e.TaskDate != "" || e.TaskIndex != nil || e.ID == "") {
		plannerError(w, status.Error(codes.InvalidArgument, "task"))
		return
	}
	if e.ID == "" && e.Version == 0 {
		e.ID = uuid.NewString()
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	if e.TaskID == "" && e.TaskDate != "" {
		tracker, ok := a.Core.(clients.TrackedTaskService)
		day, valid := parseAutomationDate(e.TaskDate)
		if !ok || !valid || e.TaskIndex == nil || *e.TaskIndex < 0 || strings.TrimSpace(e.TaskTitle) == "" {
			plannerError(w, status.Error(codes.InvalidArgument, "task"))
			return
		}
		e.TaskDate = day.Format(automationNotesDate)
		task, err := tracker.TrackTask(ctx, e.TaskDate, *e.TaskIndex, e.TaskTitle)
		if err != nil || task == nil || task.ID == "" {
			mobileJSON(w, http.StatusConflict, map[string]string{"error": views.PlannerTaskChanged})
			return
		}
		e.TaskID = task.ID
	}
	item, err := a.Calendar.SaveCalendarEvent(ctx, &pb.SaveCalendarEventRequest{UserId: a.Cfg.RootID, CreateTask: e.CreateTask, Event: &pb.CalendarEvent{
		Id: e.ID, Version: e.Version, Title: strings.TrimSpace(e.Title), StartUnix: e.Start, EndUnix: e.End, Category: strings.TrimSpace(e.Category), TaskId: e.TaskID, TaskDate: e.TaskDate, ReminderMinutes: e.Reminder, TzOffset: int32(a.Cfg.TimezoneOffsetHours),
	}})
	if err != nil {
		plannerError(w, err)
		return
	}
	mobileJSON(w, 200, plannerItem(item))
}

func (a *App) plannerDelete(w http.ResponseWriter, r *http.Request) {
	var key struct {
		ID      string `json:"id"`
		Version int64  `json:"version"`
	}
	if !readPlannerInput(w, r, &key) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	_, err := a.Calendar.DeleteCalendarEvent(ctx, &pb.DeleteCalendarEventRequest{UserId: a.Cfg.RootID, Id: key.ID, Version: key.Version})
	if err != nil {
		plannerError(w, err)
		return
	}
	mobileJSON(w, 200, map[string]bool{"success": true})
}
