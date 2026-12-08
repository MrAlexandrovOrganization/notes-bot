package webapp

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"notes-bot/frontends/telegram/clients"
	"notes-bot/frontends/telegram/resources"
	"notes-bot/frontends/web/views"
	"notes-bot/internal/taskactions"
	"notes-bot/internal/timeutil"
	pb "notes-bot/proto/automation/v1"
)

const automationNotesDate = "02-Jan-2006"

func (a *App) registerAutomationRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /automations", a.handleAutomationHome)
	mux.HandleFunc("POST /automations/track", a.handleTrackAutomation)
	mux.HandleFunc("POST /automations", a.handleCreateAutomation)
	mux.HandleFunc("POST /automations/{id}/delete", a.handleDeleteAutomation)
	mux.HandleFunc("POST /automations/executions/{id}/cancel", a.handleCancelAutomationExecution)
	a.registerWorkflowRoutes(mux)
	mux.HandleFunc("GET /automations/places", a.handlePlaces)
	mux.HandleFunc("GET /automations/places/{id}", a.handlePlaces)
	mux.HandleFunc("POST /automations/places", a.handleSavePlace)
	mux.HandleFunc("GET "+zoneBlacklistPath, a.handleZoneBlacklist)
	mux.HandleFunc("GET "+zoneBlacklistPath+"/{id}", a.handleZoneBlacklist)
	mux.HandleFunc("POST "+zoneBlacklistPath, a.handleSaveZoneBlacklistRule)
	mux.HandleFunc("POST "+zoneBlacklistPath+"/exceptions", a.handleAddZoneBlacklistException)
	a.registerPlaceMapRoutes(mux)
}

func (a *App) handleAutomationHome(w http.ResponseWriter, r *http.Request) {
	if a.Workflows != nil && len(r.URL.Query()) == 0 {
		a.handleWorkflowList(w, r)
		return
	}
	a.handleAutomations(w, r)
}

func (a *App) legacyAutomationsURL() string {
	if a.Workflows != nil {
		return "/automations?legacy=1"
	}
	return "/automations"
}

func (a *App) automationForm(w http.ResponseWriter, r *http.Request) bool {
	if a.Automations == nil {
		http.Error(w, resources.AutomationUnavailable, http.StatusServiceUnavailable)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if r.ParseForm() != nil {
		http.Error(w, resources.GeoInvalid, http.StatusBadRequest)
		return false
	}
	return true
}
func (a *App) handleAutomations(w http.ResponseWriter, r *http.Request) {
	if a.Automations == nil {
		http.Error(w, resources.AutomationUnavailable, http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	data := views.AutomationsData{RequestID: uuid.NewString(), HasWorkflowEditor: a.Workflows != nil}
	query := r.URL.Query()
	rawReminder, rawRule, taskID := query.Get("reminder"), query.Get("source_rule"), query.Get("task")
	if (rawReminder != "" && rawRule != "") || (taskID != "" && (rawReminder != "" || rawRule != "")) {
		http.Error(w, resources.GeoInvalid, http.StatusBadRequest)
		return
	}
	if query.Get("date") != "" || (rawReminder == "" && rawRule == "") {
		rawDate, err := a.resolveDate(ctx, r)
		day, valid := parseAutomationDate(rawDate)
		if err != nil || !valid {
			http.Error(w, resources.GeoInvalid, http.StatusBadRequest)
			return
		}
		data.Date = day.Format(automationNotesDate)
		data.CalendarDate = day.Format(time.DateOnly)
	}
	var sourceRuleID int64
	switch {
	case rawReminder != "":
		id, err := strconv.ParseInt(rawReminder, 10, 64)
		if err != nil || id <= 0 {
			http.Error(w, resources.GeoInvalid, http.StatusBadRequest)
			return
		}
		if a.Notifications == nil {
			http.Error(w, resources.AutomationUnavailable, http.StatusServiceUnavailable)
			return
		}
		reminder, err := a.Notifications.GetReminder(ctx, id, a.Cfg.RootID)
		if err != nil && status.Code(err) != codes.NotFound {
			http.Error(w, resources.AutomationUnavailable, http.StatusServiceUnavailable)
			return
		}
		if reminder == nil || !reminder.CreateTask || !taskactions.ValidTitle(reminder.Title) {
			http.Error(w, resources.AutomationReminderMissing, http.StatusNotFound)
			return
		}
		data.Reminder = reminder
	case rawRule != "":
		id, err := strconv.ParseInt(rawRule, 10, 64)
		if err != nil || id <= 0 {
			http.Error(w, resources.GeoInvalid, http.StatusBadRequest)
			return
		}
		sourceRuleID = id
	default:
		tasks, err := a.Core.GetTasks(ctx, data.Date)
		if err != nil {
			http.Error(w, resources.AutomationUnavailable, http.StatusServiceUnavailable)
			return
		}
		data.Tasks = tasks
	}
	out, err := a.Automations.ListRules(ctx, &pb.ListRulesRequest{UserId: a.Cfg.RootID})
	if err != nil {
		http.Error(w, resources.AutomationUnavailable, http.StatusServiceUnavailable)
		return
	}
	data.Rules = out.Rules
	if sourceRuleID != 0 {
		for _, rule := range data.Rules {
			if rule.GetId() == sourceRuleID && rule.GetCreateTask() != nil {
				data.SourceRule = rule
				break
			}
		}
		if data.SourceRule == nil {
			http.Error(w, resources.AutomationParentMissing, http.StatusNotFound)
			return
		}
	}
	runs, err := a.Automations.ListExecutions(ctx, &pb.ListExecutionsRequest{UserId: a.Cfg.RootID})
	if err != nil {
		http.Error(w, resources.AutomationUnavailable, http.StatusServiceUnavailable)
		return
	}
	for _, e := range runs.Executions {
		due := e.DueAt.AsTime().In(time.FixedZone("", a.Cfg.TimezoneOffsetHours*3600)).Format("02.01 15:04")
		data.Executions = append(data.Executions, views.AutomationExecution{
			ID: e.Id, Label: resources.AutomationExecution(e.TaskTitle, e.Status, e.ActionType, e.Attempts, due),
			CanCancel: e.Status == "pending" && e.Attempts == 0,
		})
	}
	if taskID != "" {
		for _, task := range data.Tasks {
			if task.ID == taskID {
				data.Selected = task
			}
		}
		if data.Selected == nil {
			http.Error(w, resources.AutomationChanged, http.StatusConflict)
			return
		}
	} else if rawReminder == "" && rawRule == "" {
		a.loadPlannedAutomationTasks(ctx, &data)
	}
	a.render(w, r, views.Automations(data))
}

func parseAutomationDate(raw string) (time.Time, bool) {
	for _, layout := range []string{time.DateOnly, automationNotesDate} {
		day, err := time.Parse(layout, raw)
		if err == nil && day.Year() > 0 && day.Format(layout) == raw {
			return day, true
		}
	}
	return time.Time{}, false
}

func (a *App) loadPlannedAutomationTasks(ctx context.Context, data *views.AutomationsData) {
	forecast, ok := a.Notifications.(clients.ReminderTaskForecast)
	if !ok {
		return
	}
	planned, err := forecast.ListPlannedReminderTasks(ctx, a.Cfg.RootID, data.Date)
	if err != nil {
		data.ForecastUnavailable = true
		return
	}
	for _, task := range clients.PendingReminderTasks(data.Tasks, planned) {
		data.PlannedTasks = append(data.PlannedTasks, views.AutomationPlannedTask{
			ReminderID: task.ReminderID, Title: task.Title,
			FireTime: timeutil.FormatLocalTime(task.FireAt, a.Cfg.TimezoneOffsetHours),
		})
	}
}

func (a *App) handleTrackAutomation(w http.ResponseWriter, r *http.Request) {
	if !a.automationForm(w, r) {
		return
	}
	tracker, ok := a.Core.(clients.TrackedTaskService)
	if !ok {
		http.Error(w, resources.AutomationUnavailable, http.StatusServiceUnavailable)
		return
	}
	index, err := strconv.Atoi(r.FormValue("index"))
	if err != nil || index < 0 {
		http.Error(w, resources.GeoInvalid, http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	task, err := tracker.TrackTask(ctx, r.FormValue("date"), index, r.FormValue("expected"))
	if err != nil {
		http.Error(w, resources.AutomationChanged, http.StatusConflict)
		return
	}
	query := url.Values{"date": {r.FormValue("date")}, "task": {task.ID}}
	http.Redirect(w, r, "/automations?"+query.Encode(), http.StatusSeeOther)
}

func parseAutomationOccurrence(mode, date string) (*pb.TaskOccurrence, bool) {
	switch mode {
	case "", "any":
		return nil, date == ""
	case "date":
		day, err := time.Parse(time.DateOnly, date)
		if err != nil || day.Year() <= 0 || day.Format(time.DateOnly) != date {
			return nil, false
		}
		return &pb.TaskOccurrence{Day: &pb.TaskOccurrence_Date{Date: date}}, true
	default:
		weekday, err := strconv.Atoi(mode)
		if err != nil || weekday < 1 || weekday > 7 || date != "" {
			return nil, false
		}
		return &pb.TaskOccurrence{Day: &pb.TaskOccurrence_Weekday{Weekday: pb.TaskWeekday(weekday)}}, true
	}
}

func (a *App) handleCreateAutomation(w http.ResponseWriter, r *http.Request) {
	if !a.automationForm(w, r) {
		return
	}
	minutes, e1 := strconv.Atoi(r.FormValue("minutes"))
	state, e2 := strconv.Atoi(r.FormValue("status"))
	if e1 != nil || e2 != nil || minutes < 0 || minutes > 43200 || state < 1 || state > 3 {
		http.Error(w, resources.GeoInvalid, http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	rule := &pb.Rule{DelaySeconds: int32(minutes * 60)}
	reminderID, sourceRuleID := r.PostFormValue("reminder_id"), r.PostFormValue("source_rule_id")
	taskID, taskDate := r.PostFormValue("task_id"), r.PostFormValue("date")
	occurrenceMode, occurrenceDate := r.PostFormValue("occurrence"), r.PostFormValue("occurrence_date")
	occurrence, valid := parseAutomationOccurrence(occurrenceMode, occurrenceDate)
	if !valid || (reminderID != "" && sourceRuleID != "") {
		http.Error(w, resources.GeoInvalid, http.StatusBadRequest)
		return
	}
	if reminderID != "" || sourceRuleID != "" {
		rawID := reminderID
		if sourceRuleID != "" {
			rawID = sourceRuleID
		}
		id, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil || id <= 0 || taskID != "" || taskDate != "" {
			http.Error(w, resources.GeoInvalid, http.StatusBadRequest)
			return
		}
		if sourceRuleID != "" {
			rule.Trigger = &pb.Rule_AutomationTaskStatus{AutomationTaskStatus: &pb.AutomationTaskTrigger{
				RuleId: id, TargetStatus: pb.TaskStatus(state), Occurrence: occurrence,
			}}
		} else {
			rule.Trigger = &pb.Rule_ReminderTaskStatus{ReminderTaskStatus: &pb.ReminderTaskTrigger{
				ReminderId: id, TargetStatus: pb.TaskStatus(state), Occurrence: occurrence,
			}}
		}
	} else {
		if occurrence != nil {
			http.Error(w, resources.GeoInvalid, http.StatusBadRequest)
			return
		}
		rule.Trigger = &pb.Rule_TaskStatus{TaskStatus: &pb.TaskTrigger{Date: taskDate, TaskId: taskID, TargetStatus: pb.TaskStatus(state)}}
		rule.Repeat = r.FormValue("repeat") == "yes"
	}
	if text := strings.TrimSpace(r.FormValue("text")); text != "" {
		rule.Action = &pb.Rule_Notify{Notify: &pb.NotifyAction{Text: text}}
	}
	if task := strings.TrimSpace(r.FormValue("task_text")); task != "" {
		rule.CreateTask = &pb.CreateTaskAction{Text: task}
	}
	if rule.Action == nil && rule.CreateTask == nil {
		http.Error(w, resources.AutomationNoActions, http.StatusBadRequest)
		return
	}
	_, err := a.Automations.CreateRule(ctx, &pb.CreateRuleRequest{UserId: a.Cfg.RootID, RequestId: r.FormValue("request_id"), Rule: rule})
	if err != nil {
		if rule.GetReminderTaskStatus() != nil && status.Code(err) == codes.NotFound {
			http.Error(w, resources.AutomationReminderMissing, http.StatusNotFound)
			return
		}
		if rule.GetAutomationTaskStatus() != nil && status.Code(err) == codes.NotFound {
			http.Error(w, resources.AutomationParentMissing, http.StatusNotFound)
			return
		}
		http.Error(w, resources.GeoInvalid, http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, a.legacyAutomationsURL(), http.StatusSeeOther)
}
func (a *App) handleCancelAutomationExecution(w http.ResponseWriter, r *http.Request) {
	if !a.automationForm(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, resources.GeoInvalid, http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	_, err = a.Automations.CancelExecution(ctx, &pb.CancelExecutionRequest{UserId: a.Cfg.RootID, ExecutionId: id})
	if status.Code(err) == codes.FailedPrecondition {
		http.Error(w, resources.AutomationAlreadyStarted, http.StatusConflict)
		return
	}
	if err != nil {
		http.Error(w, resources.AutomationUnavailable, http.StatusServiceUnavailable)
		return
	}
	http.Redirect(w, r, a.legacyAutomationsURL(), http.StatusSeeOther)
}

func (a *App) handleDeleteAutomation(w http.ResponseWriter, r *http.Request) {
	if !a.automationForm(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, resources.GeoInvalid, http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if _, err = a.Automations.DeleteRule(ctx, &pb.DeleteRuleRequest{UserId: a.Cfg.RootID, RuleId: id}); err != nil {
		http.Error(w, resources.AutomationUnavailable, http.StatusServiceUnavailable)
		return
	}
	http.Redirect(w, r, a.legacyAutomationsURL(), http.StatusSeeOther)
}
