package tghandlers

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/mymmrac/telego"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"notes-bot/frontends/telegram/clients"
	"notes-bot/frontends/telegram/resources"
	"notes-bot/frontends/telegram/tgfmt"
	"notes-bot/frontends/telegram/tgkeyboards"
	"notes-bot/frontends/telegram/tgstates"
	"notes-bot/internal/taskactions"
	"notes-bot/internal/timeutil"
	pb "notes-bot/proto/automation/v1"
)

const automationDayLayout = "02-Jan-2006"

func (a *App) handleAutomationAction(ctx context.Context, b *telego.Bot, q *telego.CallbackQuery, user int64, parts []string) error {
	if len(parts) < 2 {
		return nil
	}
	if a.Automations == nil {
		return replyToCallback(ctx, b, q, tgfmt.Escape(resources.AutomationUnavailable), nil)
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	uc, err := a.State.GetContext(ctx, user)
	if err != nil {
		return err
	}
	arg := ""
	if len(parts) > 2 {
		arg = parts[2]
	}
	set := func(state tgstates.UserState, draft tgstates.AutomationDraft) error {
		return a.State.UpdateContext(ctx, user, func(u *tgstates.UserContext) { u.State = state; u.AutomationDraft = draft })
	}
	startGenerated := func(d tgstates.AutomationDraft) error {
		d.RequestID = uuid.NewString()
		if err := set(tgstates.StateAutomationOccurrence, d); err != nil {
			return err
		}
		text := automationDraftSource(d) + "\n\n" + resources.AutomationOccurrencePrompt
		return replyToCallback(ctx, b, q, tgfmt.Escape(text), tgkeyboards.AutomationOccurrences(d.OccurrenceDate))
	}
	showSources := func(date string) error {
		d := a.automationSources(ctx, user, date)
		if err := set(tgstates.StateAutomationTask, d); err != nil {
			return err
		}
		return replyToCallback(ctx, b, q, tgfmt.Escape(automationSourcesPrompt(d)), tgkeyboards.AutomationTasks(d.Date, d.Choices, 0))
	}
	switch parts[1] {
	case "list":
		out, err := a.Automations.ListRules(ctx, &pb.ListRulesRequest{UserId: user})
		if err != nil {
			return replyToCallback(ctx, b, q, tgfmt.Escape(resources.AutomationUnavailable), nil)
		}
		if err = set(tgstates.StateIdle, tgstates.AutomationDraft{}); err != nil {
			return err
		}
		page, _ := strconv.Atoi(arg)
		return replyToCallback(ctx, b, q, tgfmt.Escape(resources.AutomationList), tgkeyboards.AutomationRules(out.Rules, page))
	case "new":
		date := uc.ActiveDate
		if _, ok := parseAutomationDay(date); !ok {
			date = a.automationToday()
		}
		return showSources(date)
	case "calendar":
		d := uc.AutomationDraft
		if arg == "" {
			if uc.State != tgstates.StateAutomationTask {
				return nil
			}
			if err := set(tgstates.StateAutomationSourceCalendar, d); err != nil {
				return err
			}
		} else if uc.State != tgstates.StateAutomationSourceCalendar {
			return nil
		}
		month, ok := parseAutomationDay(d.Date)
		if arg != "" {
			var err error
			month, err = time.Parse("2006-01", arg)
			ok = err == nil && month.Year() > 0
		}
		if !ok {
			return nil
		}
		return replyToCallback(ctx, b, q, tgfmt.Escape(resources.AutomationCalendarPrompt), tgkeyboards.AutomationCalendar(ctx, month, d.Date, a.automationToday()))
	case "day":
		if _, ok := parseAutomationDay(arg); uc.State != tgstates.StateAutomationSourceCalendar || !ok {
			return nil
		}
		return showSources(arg)
	case "planned":
		d := uc.AutomationDraft
		if uc.State != tgstates.StateAutomationTask || len(parts) != 4 || parts[3] != d.Date {
			return nil
		}
		id, err := strconv.ParseInt(arg, 10, 64)
		if err != nil || id <= 0 {
			return nil
		}
		date, ok := parseAutomationDay(d.Date)
		if !ok {
			return nil
		}
		for _, task := range d.Choices {
			if task.ReminderID == id {
				return startGenerated(tgstates.AutomationDraft{
					Date: d.Date, ReminderID: id, TaskTitle: task.Text, OccurrenceDate: date.Format(time.DateOnly),
				})
			}
		}
		return nil
	case "reminder":
		id, err := strconv.ParseInt(arg, 10, 64)
		if err != nil || id <= 0 || a.Notifications == nil {
			return replyToCallback(ctx, b, q, tgfmt.Escape(resources.AutomationReminderMissing), tgkeyboards.AutomationCancel())
		}
		reminder, err := a.Notifications.GetReminder(ctx, id, user)
		if err != nil && status.Code(err) != codes.NotFound {
			return err
		}
		if reminder == nil || !reminder.CreateTask || !taskactions.ValidTitle(reminder.Title) {
			return replyToCallback(ctx, b, q, tgfmt.Escape(resources.AutomationReminderMissing), tgkeyboards.AutomationCancel())
		}
		return startGenerated(tgstates.AutomationDraft{ReminderID: id, TaskTitle: reminder.Title})
	case "occurrence":
		if uc.State != tgstates.StateAutomationOccurrence {
			return nil
		}
		d := uc.AutomationDraft
		switch arg {
		case "date":
			if err := set(tgstates.StateAutomationOccurrenceDate, d); err != nil {
				return err
			}
			return replyToCallback(ctx, b, q, tgfmt.Escape(resources.AutomationDatePrompt), tgkeyboards.AutomationCancel())
		case "selected":
			if d.OccurrenceDate == "" {
				return nil
			}
		case "any":
			d.OccurrenceDate, d.OccurrenceWeekday = "", 0
		default:
			weekday, err := strconv.Atoi(arg)
			if err != nil || weekday < 1 || weekday > 7 {
				return nil
			}
			d.OccurrenceDate, d.OccurrenceWeekday = "", int32(weekday)
		}
		if err := set(tgstates.StateAutomationStatus, d); err != nil {
			return err
		}
		return replyToCallback(ctx, b, q, tgfmt.Escape(automationGeneratedStatusPrompt(d)), tgkeyboards.AutomationStatuses())
	case "tasks":
		if uc.State != tgstates.StateAutomationTask {
			return nil
		}
		page, _ := strconv.Atoi(arg)
		d := uc.AutomationDraft
		return replyToCallback(ctx, b, q, tgfmt.Escape(automationSourcesPrompt(d)), tgkeyboards.AutomationTasks(d.Date, d.Choices, page))
	case "task":
		if uc.State != tgstates.StateAutomationTask {
			return nil
		}
		index, err := strconv.Atoi(arg)
		if err != nil {
			return nil
		}
		d := uc.AutomationDraft
		if len(parts) > 3 && parts[3] != d.Date {
			return nil
		}
		expected := ""
		found := false
		for _, t := range d.Choices {
			if t.ReminderID == 0 && t.Index == index {
				expected = t.Text
				found = true
			}
		}
		if !found {
			return nil
		}
		tracker, ok := a.Core.(clients.TrackedTaskService)
		if !ok {
			return replyToCallback(ctx, b, q, tgfmt.Escape(resources.AutomationUnavailable), nil)
		}
		task, err := tracker.TrackTask(ctx, d.Date, index, expected)
		if err != nil {
			return replyToCallback(ctx, b, q, tgfmt.Escape(resources.AutomationChanged), tgkeyboards.AutomationCancel())
		}
		d.TaskID, d.TaskTitle = task.ID, task.Text
		d.Choices = nil
		if err = set(tgstates.StateAutomationStatus, d); err != nil {
			return err
		}
		return replyToCallback(ctx, b, q, tgfmt.Escape(resources.AutomationStatusPrompt), tgkeyboards.AutomationStatuses())
	case "status":
		if uc.State != tgstates.StateAutomationStatus {
			return nil
		}
		n, err := strconv.Atoi(arg)
		if err != nil || n < 1 || n > 3 {
			return nil
		}
		d := uc.AutomationDraft
		d.TargetStatus = int32(n)
		if err = set(tgstates.StateAutomationAction, d); err != nil {
			return err
		}
		return replyToCallback(ctx, b, q, tgfmt.Escape(resources.AutomationActionPrompt), tgkeyboards.AutomationActions())
	case "action":
		if uc.State != tgstates.StateAutomationAction {
			return nil
		}
		d := uc.AutomationDraft
		next, prompt := tgstates.StateAutomationText, resources.AutomationTextPrompt
		switch arg {
		case "task":
			next, prompt = tgstates.StateAutomationTaskText, resources.AutomationTaskTextPrompt
		case "both":
			d.NotifyAndCreateTask = true
		case "notify":
		default:
			return nil
		}
		if err = set(next, d); err != nil {
			return err
		}
		return replyToCallback(ctx, b, q, tgfmt.Escape(prompt), tgkeyboards.AutomationCancel())
	case "repeat":
		if uc.State != tgstates.StateAutomationRepeat || (arg != "once" && arg != "always") {
			return nil
		}
		d := uc.AutomationDraft
		d.Repeat = arg == "always"
		if err = set(tgstates.StateAutomationConfirm, d); err != nil {
			return err
		}
		return replyToCallback(ctx, b, q, tgfmt.Escape(automationConfirmation(d)), tgkeyboards.AutomationSave())
	case "save":
		if uc.State != tgstates.StateAutomationConfirm {
			return replyToCallback(ctx, b, q, tgfmt.Escape(resources.GeoStale), tgkeyboards.AutomationCancel())
		}
		d := uc.AutomationDraft
		rule := &pb.Rule{DelaySeconds: d.DelaySeconds}
		switch {
		case d.ReminderID != 0:
			rule.Trigger = &pb.Rule_ReminderTaskStatus{ReminderTaskStatus: &pb.ReminderTaskTrigger{
				ReminderId: d.ReminderID, TargetStatus: pb.TaskStatus(d.TargetStatus), Occurrence: automationDraftOccurrence(d),
			}}
		case d.ParentRuleID != 0:
			rule.Trigger = &pb.Rule_AutomationTaskStatus{AutomationTaskStatus: &pb.AutomationTaskTrigger{
				RuleId: d.ParentRuleID, TargetStatus: pb.TaskStatus(d.TargetStatus), Occurrence: automationDraftOccurrence(d),
			}}
		default:
			rule.Trigger = &pb.Rule_TaskStatus{TaskStatus: &pb.TaskTrigger{Date: d.Date, TaskId: d.TaskID, TargetStatus: pb.TaskStatus(d.TargetStatus)}}
			rule.Repeat = d.Repeat
		}
		if d.Text != "" {
			rule.Action = &pb.Rule_Notify{Notify: &pb.NotifyAction{Text: d.Text}}
		}
		if d.TaskText != "" {
			rule.CreateTask = &pb.CreateTaskAction{Text: d.TaskText}
		}
		_, err := a.Automations.CreateRule(ctx, &pb.CreateRuleRequest{UserId: user, RequestId: d.RequestID, Rule: rule})
		if d.ReminderID != 0 && status.Code(err) == codes.NotFound {
			return replyToCallback(ctx, b, q, tgfmt.Escape(resources.AutomationReminderMissing), tgkeyboards.AutomationCancel())
		}
		if d.ParentRuleID != 0 && status.Code(err) == codes.NotFound {
			return replyToCallback(ctx, b, q, tgfmt.Escape(resources.AutomationParentMissing), tgkeyboards.AutomationCancel())
		}
		if err != nil {
			return err
		}
		if err = set(tgstates.StateIdle, tgstates.AutomationDraft{}); err != nil {
			return err
		}
		return a.handleAutomationAction(ctx, b, q, user, []string{"automation", "list", "0"})
	case "view", "parent":
		rules, err := a.Automations.ListRules(ctx, &pb.ListRulesRequest{UserId: user})
		if err != nil {
			return err
		}
		for _, r := range rules.Rules {
			if strconv.FormatInt(r.Id, 10) != arg {
				continue
			}
			if parts[1] == "parent" {
				if r.GetCreateTask() == nil {
					break
				}
				return startGenerated(tgstates.AutomationDraft{ParentRuleID: r.Id, TaskTitle: r.GetCreateTask().GetText()})
			}
			var buttons [][]telego.InlineKeyboardButton
			if r.GetCreateTask() != nil {
				buttons = append(buttons, tgkeyboards.GeoButton(resources.AutomationNextStep, "automation:parent:"+arg))
			}
			buttons = append(buttons, tgkeyboards.GeoButton(resources.GeoDelete, "automation:confirmdelete:"+arg), tgkeyboards.GeoButton(resources.GeoBack, "automation:list:0"))
			return replyToCallback(ctx, b, q, tgfmt.Escape(automationConfirmation(automationDraftFromRule(r))), tgkeyboards.GeoKeyboard(buttons...))
		}
		if parts[1] == "parent" {
			return replyToCallback(ctx, b, q, tgfmt.Escape(resources.AutomationParentMissing), tgkeyboards.AutomationCancel())
		}
		return nil
	case "confirmdelete":
		return replyToCallback(ctx, b, q, tgfmt.Escape(resources.AutomationDeletePrompt), tgkeyboards.GeoKeyboard(tgkeyboards.GeoButton(resources.GeoDelete, "automation:delete:"+arg), tgkeyboards.GeoButton(resources.GeoCancel, "automation:list:0")))
	case "delete":
		id, err := strconv.ParseInt(arg, 10, 64)
		if err != nil {
			return nil
		}
		if _, err = a.Automations.DeleteRule(ctx, &pb.DeleteRuleRequest{UserId: user, RuleId: id}); err != nil {
			return err
		}
		return a.handleAutomationAction(ctx, b, q, user, []string{"automation", "list", "0"})
	case "cancelrun":
		id, err := strconv.ParseInt(arg, 10, 64)
		if err != nil || id <= 0 {
			return nil
		}
		_, err = a.Automations.CancelExecution(ctx, &pb.CancelExecutionRequest{UserId: user, ExecutionId: id})
		if status.Code(err) == codes.FailedPrecondition {
			return replyToCallback(ctx, b, q, tgfmt.Escape(resources.AutomationAlreadyStarted), tgkeyboards.GeoKeyboard(tgkeyboards.GeoButton(resources.AutomationHistory, "automation:history")))
		}
		if err != nil {
			return err
		}
		return a.handleAutomationAction(ctx, b, q, user, []string{"automation", "history"})
	case "history":
		out, err := a.Automations.ListExecutions(ctx, &pb.ListExecutionsRequest{UserId: user})
		if err != nil {
			return err
		}
		var lines []string
		var buttons [][]telego.InlineKeyboardButton
		for _, e := range out.Executions[:min(10, len(out.Executions))] {
			due := e.DueAt.AsTime().In(time.FixedZone("", a.Cfg.TimezoneOffsetHours*3600)).Format("02.01 15:04")
			line := resources.AutomationExecution(e.TaskTitle, e.Status, e.ActionType, e.Attempts, due)
			if e.Status == "pending" && e.Attempts == 0 {
				number := len(buttons) + 1
				line = fmt.Sprintf("%d. %s", number, line)
				buttons = append(buttons, tgkeyboards.GeoButton(fmt.Sprintf("%s №%d", resources.AutomationCancelExecution, number), fmt.Sprintf("automation:cancelrun:%d", e.Id)))
			}
			lines = append(lines, line)
		}
		text := strings.Join(lines, "\n")
		if text == "" {
			text = resources.AutomationNoHistory
		}
		buttons = append(buttons, tgkeyboards.GeoButton(resources.GeoBack, "automation:list:0"))
		return replyToCallback(ctx, b, q, tgfmt.Escape(text), tgkeyboards.GeoKeyboard(buttons...))
	}
	return nil
}

func parseAutomationDay(value string) (time.Time, bool) {
	date, err := time.Parse(automationDayLayout, value)
	return date, err == nil && date.Year() > 0 && date.Format(automationDayLayout) == value
}

func (a *App) automationToday() string {
	if a.Cfg == nil {
		return time.Now().UTC().Format(automationDayLayout)
	}
	return timeutil.TodayDate(a.Cfg.TimezoneOffsetHours, a.Cfg.DayStartHour)
}

func (a *App) automationSources(ctx context.Context, user int64, date string) tgstates.AutomationDraft {
	d := tgstates.AutomationDraft{Date: date, RequestID: uuid.NewString()}
	readCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	tasks, err := a.Core.GetTasks(readCtx, date)
	cancel()
	if err != nil {
		d.TasksUnavailable = true
	} else {
		for _, task := range tasks {
			d.Choices = append(d.Choices, tgstates.AutomationChoice{Index: task.Index, Text: task.Text})
		}
	}
	if forecast, ok := a.Notifications.(clients.ReminderTaskForecast); ok {
		forecastCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		planned, err := forecast.ListPlannedReminderTasks(forecastCtx, user, date)
		cancel()
		if err != nil {
			d.ForecastUnavailable = true
			return d
		}
		zone := time.UTC
		if a.Cfg != nil {
			zone = time.FixedZone("", a.Cfg.TimezoneOffsetHours*3600)
		}
		for _, task := range clients.PendingReminderTasks(tasks, planned) {
			d.Choices = append(d.Choices, tgstates.AutomationChoice{
				ReminderID: task.ReminderID, Text: task.Title, FireTime: task.FireAt.In(zone).Format("02.01 15:04"),
			})
		}
	}
	return d
}

func automationSourcesPrompt(d tgstates.AutomationDraft) string {
	date, _ := parseAutomationDay(d.Date)
	lines := []string{resources.AutomationMenu, resources.AutomationDateLabel + " — " + date.Format("02.01.2006")}
	if len(d.Choices) > 0 {
		lines = append(lines, resources.AutomationChoose, "📋 "+resources.AutomationExistingTasks+" · 🕒 "+resources.AutomationPlannedTasks)
	} else if !d.ForecastUnavailable && !d.TasksUnavailable {
		lines = append(lines, resources.AutomationNoSources)
	}
	if d.TasksUnavailable {
		lines = append(lines, resources.AutomationTasksUnavailable)
	}
	if d.ForecastUnavailable {
		lines = append(lines, resources.AutomationForecastUnavailable)
	}
	return strings.Join(lines, "\n")
}

func automationStateText(a *App, ctx context.Context, b *telego.Bot, _ *telego.Update, chat, user int64, text string, uc *tgstates.UserContext) {
	d := uc.AutomationDraft
	next := uc.State
	prompt := ""
	kb := tgkeyboards.AutomationCancel()
	switch uc.State {
	case tgstates.StateAutomationSourceCalendar:
		if day, ok := parseAutomationDay(d.Date); ok {
			a.replyToStateMessage(ctx, b, chat, user, tgfmt.Escape(resources.AutomationCalendarPrompt), tgkeyboards.AutomationCalendar(ctx, day, d.Date, a.automationToday()))
		}
		return
	case tgstates.StateAutomationOccurrence:
		a.replyToStateMessage(ctx, b, chat, user, tgfmt.Escape(resources.AutomationOccurrencePrompt), tgkeyboards.AutomationOccurrences(d.OccurrenceDate))
		return
	case tgstates.StateAutomationOccurrenceDate:
		date, err := time.Parse(time.DateOnly, strings.TrimSpace(text))
		if err != nil || date.Year() <= 0 {
			a.replyToStateMessage(ctx, b, chat, user, tgfmt.Escape(resources.AutomationDatePrompt), kb)
			return
		}
		d.OccurrenceDate = date.Format(time.DateOnly)
		next, prompt, kb = tgstates.StateAutomationStatus, automationGeneratedStatusPrompt(d), tgkeyboards.AutomationStatuses()
	case tgstates.StateAutomationText:
		if n := utf8.RuneCountInString(text); n > 0 && n <= 500 {
			d.Text = text
			next, prompt = tgstates.StateAutomationDelay, resources.AutomationDelayPrompt
			if d.NotifyAndCreateTask {
				next, prompt = tgstates.StateAutomationTaskText, resources.AutomationTaskTextPrompt
			}
		}
	case tgstates.StateAutomationTaskText:
		if taskactions.ValidTitle(strings.TrimSpace(text)) {
			d.TaskText = strings.TrimSpace(text)
			next, prompt = tgstates.StateAutomationDelay, resources.AutomationDelayPrompt
		}
	case tgstates.StateAutomationDelay:
		n, err := strconv.Atoi(text)
		if err == nil && n >= 0 && n <= 43200 {
			d.DelaySeconds = int32(n * 60)
			next = tgstates.StateAutomationRepeat
			prompt = resources.AutomationRepeatPrompt
			kb = tgkeyboards.AutomationFrequency()
			if d.ReminderID != 0 || d.ParentRuleID != 0 {
				next, prompt, kb = tgstates.StateAutomationConfirm, automationConfirmation(d), tgkeyboards.AutomationSave()
			}
		}
	}
	if prompt == "" {
		prompt = resources.GeoInvalid
	} else if err := a.State.UpdateContext(ctx, user, func(u *tgstates.UserContext) { u.State = next; u.AutomationDraft = d }); err != nil {
		return
	}
	a.replyToStateMessage(ctx, b, chat, user, tgfmt.Escape(prompt), kb)
}

func automationDraftOccurrence(d tgstates.AutomationDraft) *pb.TaskOccurrence {
	if d.OccurrenceDate != "" {
		return &pb.TaskOccurrence{Day: &pb.TaskOccurrence_Date{Date: d.OccurrenceDate}}
	}
	if d.OccurrenceWeekday != 0 {
		return &pb.TaskOccurrence{Day: &pb.TaskOccurrence_Weekday{Weekday: pb.TaskWeekday(d.OccurrenceWeekday)}}
	}
	return nil
}

func automationDraftFromRule(r *pb.Rule) tgstates.AutomationDraft {
	d := tgstates.AutomationDraft{
		TaskTitle: r.TaskTitle, DelaySeconds: r.DelaySeconds, Repeat: r.Repeat,
		Text: r.GetNotify().GetText(), TaskText: r.GetCreateTask().GetText(),
	}
	var occurrence *pb.TaskOccurrence
	if reminder := r.GetReminderTaskStatus(); reminder != nil {
		d.ReminderID, d.TargetStatus, occurrence = reminder.GetReminderId(), int32(reminder.GetTargetStatus()), reminder.GetOccurrence()
	} else if parent := r.GetAutomationTaskStatus(); parent != nil {
		d.ParentRuleID, d.TargetStatus, occurrence = parent.GetRuleId(), int32(parent.GetTargetStatus()), parent.GetOccurrence()
	} else {
		task := r.GetTaskStatus()
		d.Date, d.TargetStatus = task.GetDate(), int32(task.GetTargetStatus())
	}
	d.OccurrenceDate = occurrence.GetDate()
	d.OccurrenceWeekday = int32(occurrence.GetWeekday())
	return d
}

func automationDraftSource(d tgstates.AutomationDraft) string {
	if d.ReminderID != 0 {
		return resources.AutomationReminderSource(d.TaskTitle)
	}
	if d.ParentRuleID != 0 {
		return resources.AutomationRuleSource(d.TaskTitle)
	}
	return resources.AutomationTaskSource(d.TaskTitle, d.Date)
}

func automationGeneratedStatusPrompt(d tgstates.AutomationDraft) string {
	return automationDraftSource(d) + "\n" + resources.AutomationOccurrenceLabel(automationDraftOccurrence(d)) + "\n\n" + resources.AutomationStatusPrompt
}

func automationConfirmation(d tgstates.AutomationDraft) string {
	frequency, occurrence := resources.AutomationOnce, ""
	if d.ReminderID != 0 || d.ParentRuleID != 0 {
		frequency = resources.AutomationOncePerTask
		occurrence = resources.AutomationOccurrenceLabel(automationDraftOccurrence(d))
	} else if d.Repeat {
		frequency = resources.AutomationRepeat
	}
	return resources.AutomationConfirm(automationDraftSource(d), d.TargetStatus, d.DelaySeconds/60, d.Text, d.TaskText, frequency, occurrence)
}
func (a *App) RunAutomationDeliveries(ctx context.Context, b *telego.Bot) {
	if a.Automations == nil {
		return
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		for i := 0; i < 10; i++ {
			found, err := a.deliverAutomation(ctx, b)
			if err != nil {
				if ctx.Err() == nil {
					a.Logger.Warn("automation delivery failed; retry retained")
				}
				break
			}
			if !found {
				break
			}
		}
	}
}
func (a *App) deliverAutomation(ctx context.Context, b *telego.Bot) (bool, error) {
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	out, err := a.Automations.ClaimDelivery(callCtx, &pb.ClaimDeliveryRequest{UserId: a.Cfg.RootID})
	cancel()
	if err != nil {
		return false, err
	}
	d := out.GetDelivery()
	if d == nil {
		return false, nil
	}
	return true, a.sendLeasedNotification(ctx, b, tgfmt.Escape(resources.AutomationNotice(d.Text)), d.ExpiresAt.AsTime(), func(ctx context.Context, success bool) error {
		_, err := a.Automations.CompleteDelivery(ctx, &pb.CompleteDeliveryRequest{UserId: a.Cfg.RootID, DeliveryId: d.Id, LeaseToken: d.LeaseToken, Success: success})
		return err
	})
}
