package webapp

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"

	"notes-bot/frontends/telegram/clients"
	"notes-bot/frontends/web/views"
	"notes-bot/internal/timeutil"
	pb "notes-bot/proto/automation/v1"
)

const workflowTimeout = 8 * time.Second

func (a *App) registerWorkflowRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /automations/workflows/new", a.handleWorkflowEditor)
	mux.HandleFunc("GET /automations/workflows/{id}", a.handleWorkflowEditor)
	mux.HandleFunc("GET /automations/workflows/tasks", a.handleWorkflowTasks)
	mux.HandleFunc("POST /automations/workflows/tasks/track", a.handleTrackWorkflowTask)
	mux.HandleFunc("POST /automations/workflows", a.handleSaveWorkflow)
	mux.HandleFunc("POST /automations/workflows/{id}/toggle", a.handleToggleWorkflow)
	mux.HandleFunc("POST /automations/workflows/{id}/delete", a.handleDeleteWorkflow)
}

func (a *App) workflowAvailable(w http.ResponseWriter) bool {
	if a.Workflows != nil {
		return true
	}
	http.Error(w, views.WorkflowUnavailable, http.StatusServiceUnavailable)
	return false
}

func (a *App) handleWorkflowList(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), workflowTimeout)
	defer cancel()
	var workflows *pb.ListWorkflowsResponse
	var runs *pb.ListWorkflowRunsResponse
	var workflowsErr, runsErr error
	var requests sync.WaitGroup
	requests.Go(func() {
		workflows, workflowsErr = a.Workflows.ListWorkflows(ctx, &pb.ListWorkflowsRequest{UserId: a.Cfg.RootID})
	})
	requests.Go(func() {
		runs, runsErr = a.Workflows.ListWorkflowRuns(ctx, &pb.ListWorkflowRunsRequest{UserId: a.Cfg.RootID})
	})
	requests.Wait()

	d := views.WorkflowsPageData{
		Workflows: workflows.GetWorkflows(), Runs: runs.GetRuns(), ShowLegacy: a.Automations != nil,
		WorkflowError: workflowsErr != nil, RunsError: runsErr != nil,
		LocationsInSettings: strings.Contains(r.UserAgent(), "NotesLocationsSettings/1"),
		Timezone:            time.FixedZone("", a.Cfg.TimezoneOffsetHours*3600),
	}
	if workflowsErr != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	a.render(w, r, views.WorkflowsPage(d))
}

func (a *App) findWorkflow(ctx context.Context, id int64) (*pb.Workflow, error) {
	out, err := a.Workflows.ListWorkflows(ctx, &pb.ListWorkflowsRequest{UserId: a.Cfg.RootID})
	if err != nil {
		return nil, err
	}
	for _, workflow := range out.GetWorkflows() {
		if workflow.GetId() == id {
			return workflow, nil
		}
	}
	return nil, status.Error(codes.NotFound, "workflow not found")
}

func workflowMutationError(err error) (int, string) {
	switch status.Convert(err).Message() {
	case "task condition references a step that is not always executed earlier":
		return http.StatusBadRequest, views.WorkflowDependencyError
	case "place trigger references a removed place":
		return http.StatusBadRequest, views.WorkflowPlaceMissing
	case "reminder trigger references a removed reminder", "reminder trigger requires a reminder that creates tasks":
		return http.StatusBadRequest, views.WorkflowReminderSourceMissing
	case "workflow trigger references a removed workflow", "workflow trigger references a step that does not create tasks":
		return http.StatusBadRequest, views.WorkflowTaskSourceMissing
	case "workflow task trigger creates a cycle":
		return http.StatusBadRequest, views.WorkflowTriggerCycle
	case "location service is not configured", "places temporarily unavailable":
		return http.StatusServiceUnavailable, views.WorkflowPlacesUnavailable
	case "workflow needs at least one step", "branch needs at least one step", "condition group needs at least one condition":
		return http.StatusBadRequest, views.WorkflowEmptyError
	}
	switch status.Code(err) {
	case codes.InvalidArgument:
		return http.StatusBadRequest, views.WorkflowInvalid
	case codes.Aborted, codes.AlreadyExists, codes.FailedPrecondition:
		return http.StatusConflict, views.WorkflowConflict
	case codes.NotFound:
		return http.StatusNotFound, views.WorkflowMissing
	default:
		return http.StatusServiceUnavailable, views.WorkflowUnavailable
	}
}

func (a *App) handleWorkflowEditor(w http.ResponseWriter, r *http.Request) {
	if !a.workflowAvailable(w) {
		return
	}
	workflow := &pb.Workflow{}
	if rawID := r.PathValue("id"); rawID != "" {
		id, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil || id < 1 {
			http.NotFound(w, r)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), workflowTimeout)
		defer cancel()
		workflow, err = a.findWorkflow(ctx, id)
		if err != nil {
			code, message := workflowMutationError(err)
			http.Error(w, message, code)
			return
		}
	}
	a.renderWorkflowEditor(w, r, views.WorkflowEditorData{Workflow: workflow, RequestID: uuid.NewString()}, http.StatusOK)
}

func (a *App) renderWorkflowEditor(w http.ResponseWriter, r *http.Request, d views.WorkflowEditorData, code int) {
	ctx, cancel := context.WithTimeout(r.Context(), workflowTimeout)
	defer cancel()
	var places *pb.ListWorkflowPlacesResponse
	var availableWorkflows *pb.ListWorkflowsResponse
	var reminders []*clients.ReminderInfo
	var today string
	var placesErr, workflowsErr, remindersErr error
	var requests sync.WaitGroup
	requests.Go(func() {
		places, placesErr = a.Workflows.ListWorkflowPlaces(ctx, &pb.ListWorkflowPlacesRequest{UserId: a.Cfg.RootID})
	})
	requests.Go(func() {
		availableWorkflows, workflowsErr = a.Workflows.ListWorkflows(ctx, &pb.ListWorkflowsRequest{UserId: a.Cfg.RootID})
	})
	if a.Notifications != nil {
		requests.Go(func() {
			reminders, remindersErr = a.Notifications.ListReminders(ctx, a.Cfg.RootID)
		})
	}
	if a.Core != nil {
		requests.Go(func() {
			if date, err := a.Core.GetTodayDate(ctx); err == nil {
				if parsed, ok := parseAutomationDate(date); ok {
					today = parsed.Format(time.DateOnly)
				}
			}
		})
	}
	requests.Wait()

	data, err := (protojson.MarshalOptions{UseEnumNumbers: true}).Marshal(d.Workflow)
	if err != nil {
		http.Error(w, views.WorkflowUnavailable, http.StatusServiceUnavailable)
		return
	}
	d.JSON, d.Today, d.Places, d.PlacesError = string(data), today, places.GetPlaces(), placesErr != nil
	d.ReminderSourcesError = a.Notifications == nil || remindersErr != nil
	if !d.ReminderSourcesError {
		for _, reminder := range reminders {
			if reminder == nil || reminder.ID <= 0 || !reminder.IsActive || !reminder.CreateTask {
				continue
			}
			source := views.WorkflowReminderSource{ID: reminder.ID, Title: reminder.Title}
			if !reminder.NextFireAt.IsZero() {
				source.NextFire = timeutil.FormatLocalTime(reminder.NextFireAt, a.Cfg.TimezoneOffsetHours)
			}
			d.ReminderSources = append(d.ReminderSources, source)
		}
	}
	d.WorkflowSourcesError = workflowsErr != nil
	if !d.WorkflowSourcesError {
		for _, other := range availableWorkflows.GetWorkflows() {
			if other.GetId() <= 0 || other.GetId() == d.Workflow.GetId() {
				continue
			}
			steps := appendWorkflowTaskSources(nil, other.GetSteps(), "")
			if len(steps) > 0 {
				d.WorkflowSources = append(d.WorkflowSources, views.WorkflowTaskSource{ID: other.GetId(), Name: other.GetName(), Steps: steps})
			}
		}
	}
	if code != http.StatusOK {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(code)
	}
	a.render(w, r, views.WorkflowEditor(d))
}

func appendWorkflowTaskSources(out []views.WorkflowTaskSourceStep, steps []*pb.WorkflowStep, prefix string) []views.WorkflowTaskSourceStep {
	for i, step := range steps {
		position := prefix + strconv.Itoa(i+1)
		switch action := step.GetKind().(type) {
		case *pb.WorkflowStep_CreateTask:
			out = append(out, views.WorkflowTaskSourceStep{ID: step.GetId(), Position: position, Title: action.CreateTask})
		case *pb.WorkflowStep_CreateReminder:
			if action.CreateReminder.GetCreateTask() {
				out = append(out, views.WorkflowTaskSourceStep{
					ID: step.GetId(), Position: position, Title: action.CreateReminder.GetTitle(), Reminder: true,
				})
			}
		case *pb.WorkflowStep_Branch:
			out = appendWorkflowTaskSources(out, action.Branch.GetThenSteps(), position+".да.")
			out = appendWorkflowTaskSources(out, action.Branch.GetElseSteps(), position+".иначе.")
		}
	}
	return out
}

func (a *App) workflowForm(w http.ResponseWriter, r *http.Request) bool {
	if !a.workflowAvailable(w) {
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 512<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, views.WorkflowInvalid, http.StatusBadRequest)
		return false
	}
	return true
}

func (a *App) handleSaveWorkflow(w http.ResponseWriter, r *http.Request) {
	if !a.workflowForm(w, r) {
		return
	}
	workflow := &pb.Workflow{}
	requestID, taskIndex, taskText := r.PostFormValue("request_id"), r.PostFormValue("task_index"), r.PostFormValue("task_text")
	if err := (protojson.UnmarshalOptions{RecursionLimit: 80}).Unmarshal([]byte(r.PostFormValue("workflow")), workflow); err != nil {
		http.Error(w, views.WorkflowInvalid, http.StatusBadRequest)
		return
	}
	if _, err := uuid.Parse(requestID); err != nil {
		http.Error(w, views.WorkflowInvalid, http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), workflowTimeout)
	defer cancel()
	d := views.WorkflowEditorData{Workflow: workflow, RequestID: requestID, TaskIndex: taskIndex, TaskText: taskText}
	if trigger := workflow.GetTrigger().GetTaskStatus(); trigger != nil && trigger.GetTaskId() == "" {
		if err := a.resolveWorkflowTask(ctx, trigger, taskIndex, taskText); err != nil {
			code, message := workflowMutationError(err)
			if code == http.StatusBadRequest || code == http.StatusConflict {
				message = views.WorkflowTaskChanged
			}
			d.Error = message
			a.renderWorkflowEditor(w, r, d, code)
			return
		}
	}
	if _, err := a.Workflows.SaveWorkflow(ctx, &pb.SaveWorkflowRequest{UserId: a.Cfg.RootID, RequestId: requestID, Workflow: workflow}); err != nil {
		code, message := workflowMutationError(err)
		d.Error = message
		a.renderWorkflowEditor(w, r, d, code)
		return
	}
	http.Redirect(w, r, "/automations", http.StatusSeeOther)
}

func (a *App) resolveWorkflowTask(ctx context.Context, trigger *pb.TaskTrigger, taskIndex, taskText string) error {
	date, task, err := a.trackWorkflowTask(ctx, trigger.GetDate(), taskIndex, taskText)
	if err != nil {
		return err
	}
	trigger.Date, trigger.TaskId = date, task.ID
	return nil
}

func (a *App) trackWorkflowTask(ctx context.Context, rawDate, taskIndex, taskText string) (string, *clients.Task, error) {
	tracker, ok := a.Core.(clients.TrackedTaskService)
	if !ok {
		return "", nil, status.Error(codes.Unavailable, "no task tracker")
	}
	day, valid := parseAutomationDate(rawDate)
	index, err := strconv.ParseInt(taskIndex, 10, 32)
	if !valid || err != nil || index < 0 || taskText == "" {
		return "", nil, status.Error(codes.InvalidArgument, "invalid task choice")
	}
	date := day.Format(automationNotesDate)
	task, err := tracker.TrackTask(ctx, date, int(index), taskText)
	if code := status.Code(err); code == codes.Unavailable || code == codes.DeadlineExceeded || code == codes.Canceled {
		return "", nil, err
	}
	if err != nil || task == nil || task.ID == "" {
		return "", nil, status.Error(codes.Aborted, "task changed")
	}
	return date, task, nil
}

func workflowFormIdentity(r *http.Request) (id, revision int64, valid bool) {
	id, idErr := strconv.ParseInt(r.PathValue("id"), 10, 64)
	revision, revisionErr := strconv.ParseInt(r.PostFormValue("revision"), 10, 64)
	return id, revision, idErr == nil && revisionErr == nil && id > 0 && revision > 0
}

func (a *App) handleToggleWorkflow(w http.ResponseWriter, r *http.Request) {
	if !a.workflowForm(w, r) {
		return
	}
	id, revision, valid := workflowFormIdentity(r)
	enabled, err := strconv.ParseBool(r.PostFormValue("enabled"))
	if !valid || err != nil {
		http.Error(w, views.WorkflowInvalid, http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), workflowTimeout)
	defer cancel()
	workflow, err := a.findWorkflow(ctx, id)
	if err == nil && workflow.GetRevision() != revision {
		err = status.Error(codes.Aborted, "workflow revision changed")
	}
	if err == nil && workflow.GetEnabled() != enabled {
		workflow.Enabled = enabled
		_, err = a.Workflows.SaveWorkflow(ctx, &pb.SaveWorkflowRequest{UserId: a.Cfg.RootID, RequestId: uuid.NewString(), Workflow: workflow})
	}
	if err != nil {
		code, message := workflowMutationError(err)
		http.Error(w, message, code)
		return
	}
	http.Redirect(w, r, "/automations", http.StatusSeeOther)
}

func (a *App) handleDeleteWorkflow(w http.ResponseWriter, r *http.Request) {
	if !a.workflowForm(w, r) {
		return
	}
	id, revision, valid := workflowFormIdentity(r)
	if !valid {
		http.Error(w, views.WorkflowInvalid, http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), workflowTimeout)
	defer cancel()
	_, err := a.Workflows.DeleteWorkflow(ctx, &pb.DeleteWorkflowRequest{UserId: a.Cfg.RootID, Id: id, Revision: revision})
	if err != nil {
		code, message := workflowMutationError(err)
		http.Error(w, message, code)
		return
	}
	http.Redirect(w, r, "/automations", http.StatusSeeOther)
}

type workflowTaskOption struct {
	ID    string `json:"id,omitempty"`
	Index int    `json:"index"`
	Text  string `json:"text"`
}

type workflowPlannedTaskOption struct {
	ReminderID string `json:"reminder_id"`
	Title      string `json:"title"`
	FireTime   string `json:"fire_time"`
}

type workflowTaskOptions struct {
	Date               string                      `json:"date"`
	Tasks              []workflowTaskOption        `json:"tasks"`
	Planned            []workflowPlannedTaskOption `json:"planned,omitempty"`
	PlannedUnavailable bool                        `json:"planned_unavailable,omitempty"`
}

func (a *App) handleWorkflowTasks(w http.ResponseWriter, r *http.Request) {
	if !a.workflowAvailable(w) {
		return
	}
	day, valid := parseAutomationDate(r.URL.Query().Get("date"))
	if !valid {
		http.Error(w, views.WorkflowInvalid, http.StatusBadRequest)
		return
	}
	if a.Core == nil {
		http.Error(w, views.WorkflowUnavailable, http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), workflowTimeout)
	defer cancel()
	date := day.Format(automationNotesDate)
	var forecast []clients.PlannedReminderTask
	var forecastUnavailable bool
	var requests sync.WaitGroup
	if r.URL.Query().Get("include") == "planned" {
		if service, ok := a.Notifications.(clients.ReminderTaskForecast); ok {
			requests.Go(func() {
				forecastCtx, stop := context.WithTimeout(ctx, 3*time.Second)
				defer stop()
				planned, err := service.ListPlannedReminderTasks(forecastCtx, a.Cfg.RootID, date)
				forecast, forecastUnavailable = planned, err != nil
			})
		} else {
			forecastUnavailable = true
		}
	}
	tasks, err := a.Core.GetTasks(ctx, date)
	if err != nil {
		cancel()
	}
	requests.Wait()
	if err != nil {
		http.Error(w, views.WorkflowUnavailable, http.StatusServiceUnavailable)
		return
	}
	options := workflowTaskOptions{Date: date, Tasks: make([]workflowTaskOption, 0, len(tasks)), PlannedUnavailable: forecastUnavailable}
	materialized := make(map[int64]bool)
	for _, task := range tasks {
		if task != nil {
			options.Tasks = append(options.Tasks, workflowTaskOption{ID: task.ID, Index: task.Index, Text: task.Text})
			if task.ReminderID > 0 && (task.GeneratedTaskDate == "" || task.GeneratedTaskDate == date) {
				materialized[task.ReminderID] = true
			}
		}
	}
	for _, task := range clients.PendingReminderTasks(tasks, forecast) {
		if !materialized[task.ReminderID] && task.ReminderID > 0 {
			options.Planned = append(options.Planned, workflowPlannedTaskOption{
				ReminderID: strconv.FormatInt(task.ReminderID, 10), Title: task.Title,
				FireTime: timeutil.FormatLocalTime(task.FireAt, a.Cfg.TimezoneOffsetHours),
			})
		}
	}
	writeWorkflowJSON(w, options)
}

func (a *App) handleTrackWorkflowTask(w http.ResponseWriter, r *http.Request) {
	if !a.workflowAvailable(w) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, views.WorkflowInvalid, http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), workflowTimeout)
	defer cancel()
	date, task, err := a.trackWorkflowTask(ctx, r.PostFormValue("date"), r.PostFormValue("index"), r.PostFormValue("expected"))
	if err != nil {
		code, _ := workflowMutationError(err)
		http.Error(w, views.WorkflowTaskChanged, code)
		return
	}
	writeWorkflowJSON(w, struct {
		Date string `json:"date"`
		ID   string `json:"id"`
		Text string `json:"text"`
	}{Date: date, ID: task.ID, Text: task.Text})
}

func writeWorkflowJSON(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_ = json.NewEncoder(w).Encode(data)
}
