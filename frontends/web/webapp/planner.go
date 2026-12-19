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
	ID        string `json:"id"`
	Version   int64  `json:"version"`
	Title     string `json:"title"`
	Start     int64  `json:"start_unix"`
	End       int64  `json:"end_unix"`
	Category  string `json:"category"`
	TaskID    string `json:"task_id"`
	TaskDate  string `json:"task_date"`
	Reminder  int32  `json:"reminder_minutes"`
	TaskIndex *int   `json:"task_index,omitempty"`
	TaskTitle string `json:"task_title,omitempty"`
}

func plannerItem(e *pb.CalendarEvent) plannerEvent {
	return plannerEvent{ID: e.Id, Version: e.Version, Title: e.Title, Start: e.StartUnix, End: e.EndUnix, Category: e.Category, TaskID: e.TaskId, TaskDate: e.TaskDate, Reminder: e.ReminderMinutes}
}

func (a *App) registerPlannerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /automations/planner", func(w http.ResponseWriter, r *http.Request) { a.render(w, r, views.Planner()) })
	mux.HandleFunc("GET /automations/planner/data", a.plannerData)
	mux.HandleFunc("POST /automations/planner/save", a.plannerSave)
	mux.HandleFunc("POST /automations/planner/delete", a.plannerDelete)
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
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	list, err := a.Calendar.ListCalendarEvents(ctx, &pb.ListCalendarEventsRequest{UserId: a.Cfg.RootID})
	if err != nil {
		plannerError(w, err)
		return
	}
	events := make([]plannerEvent, 0, len(list.Events))
	for _, e := range list.Events {
		events = append(events, plannerItem(e))
	}
	key := day.Format(automationNotesDate)
	items, err := a.Core.GetTasks(ctx, key)
	if err != nil {
		plannerError(w, err)
		return
	}
	tasks := make([]plannerTask, 0, len(items))
	for _, t := range items {
		if t.State == notes.TaskState_TASK_STATE_PENDING {
			tasks = append(tasks, plannerTask{ID: t.ID, Title: t.Text, Index: t.Index, Date: key})
		}
	}
	mobileJSON(w, 200, map[string]any{"today": today, "offset": a.Cfg.TimezoneOffsetHours, "events": events, "tasks": tasks})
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
	item, err := a.Calendar.SaveCalendarEvent(ctx, &pb.SaveCalendarEventRequest{UserId: a.Cfg.RootID, Event: &pb.CalendarEvent{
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
