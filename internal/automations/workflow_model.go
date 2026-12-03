package automations

import (
	"errors"
	"maps"
	"strconv"
	"time"

	"github.com/google/uuid"

	"notes-bot/internal/automationevents"
	"notes-bot/internal/taskactions"
	pb "notes-bot/proto/automation/v1"
)

const (
	workflowDate         = "02-Jan-2006"
	workflowMaxDepth     = 6
	workflowMaxSteps     = 48
	workflowMaxSeconds   = 30 * 24 * 60 * 60
	workflowTask         = "task"
	workflowPlace        = "place"
	workflowReminderTask = "reminder_task"
	workflowProducedTask = "workflow_task"
)

type workflowMatch struct {
	kind, subject, value string
}

func validWorkflowUUID(raw string) bool {
	id, err := uuid.Parse(raw)
	return err == nil && id != uuid.Nil && id.String() == raw
}

func validWorkflowDate(raw string) bool {
	d, err := time.Parse(workflowDate, raw)
	return err == nil && d.Year() > 0 && d.Format(workflowDate) == raw
}

func validateWorkflow(w *pb.Workflow) (workflowMatch, error) {
	if w == nil || w.GetId() < 0 || (w.GetId() == 0 && w.GetRevision() != 0) || (w.GetId() > 0 && w.GetRevision() < 1) {
		return workflowMatch{}, errors.New("invalid workflow revision")
	}
	if !taskactions.ValidTitle(w.GetName()) {
		return workflowMatch{}, errors.New("invalid workflow name")
	}
	if len(w.GetSteps()) == 0 {
		return workflowMatch{}, errors.New("workflow needs at least one step")
	}
	seen := make(map[string]bool)
	if err := validateWorkflowSteps(w.GetSteps(), make(map[string]bool), seen, 1); err != nil {
		return workflowMatch{}, err
	}
	switch trigger := w.GetTrigger().GetKind().(type) {
	case *pb.WorkflowTrigger_Place:
		p := trigger.Place
		if !validWorkflowUUID(p.GetPlaceId()) || (p.GetTransition() != "enter" && p.GetTransition() != "exit") {
			return workflowMatch{}, errors.New("invalid place trigger")
		}
		return workflowMatch{workflowPlace, p.GetPlaceId(), p.GetTransition()}, nil
	case *pb.WorkflowTrigger_TaskStatus:
		t := trigger.TaskStatus
		if !validWorkflowDate(t.GetDate()) || !validWorkflowUUID(t.GetTaskId()) || !automationevents.ValidStatus(t.GetTargetStatus()) {
			return workflowMatch{}, errors.New("invalid task trigger")
		}
		return workflowMatch{workflowTask, automationevents.Subject(t.GetDate(), t.GetTaskId()), strconv.Itoa(int(t.GetTargetStatus()))}, nil
	case *pb.WorkflowTrigger_ReminderTaskStatus:
		t := trigger.ReminderTaskStatus
		if t.GetReminderId() <= 0 || !automationevents.ValidStatus(t.GetTargetStatus()) || !validOccurrence(t.GetOccurrence()) {
			return workflowMatch{}, errors.New("invalid scheduled task trigger")
		}
		return workflowMatch{workflowReminderTask, automationevents.ReminderSubject(t.GetReminderId()), strconv.Itoa(int(t.GetTargetStatus()))}, nil
	case *pb.WorkflowTrigger_WorkflowTaskStatus:
		t := trigger.WorkflowTaskStatus
		if t.GetWorkflowId() <= 0 || !validWorkflowUUID(t.GetStepId()) || !automationevents.ValidStatus(t.GetTargetStatus()) {
			return workflowMatch{}, errors.New("invalid workflow task trigger")
		}
		return workflowMatch{workflowProducedTask, workflowTaskSubject(t.GetWorkflowId(), t.GetStepId()), strconv.Itoa(int(t.GetTargetStatus()))}, nil
	default:
		return workflowMatch{}, errors.New("workflow needs a trigger")
	}
}

func workflowTaskSubject(workflowID int64, stepID string) string {
	return strconv.FormatInt(workflowID, 10) + ":" + stepID
}

func workflowStepCreatesTask(step *pb.WorkflowStep) bool {
	return step.GetCreateTask() != "" || step.GetCreateReminder().GetCreateTask()
}

// A task output may be used only when its create step dominates the reference.
// A task created on one branch is available inside that branch and invisible at the join.
func validateWorkflowSteps(steps []*pb.WorkflowStep, available, seen map[string]bool, depth int) error {
	for _, step := range steps {
		id := step.GetId()
		if len(seen) >= workflowMaxSteps || depth > workflowMaxDepth {
			return errors.New("too many workflow steps or branches")
		}
		if !validWorkflowUUID(id) || seen[id] {
			return errors.New("invalid or duplicate step id")
		}
		seen[id] = true
		switch value := step.GetKind().(type) {
		case *pb.WorkflowStep_CreateTask:
			if !taskactions.ValidTitle(value.CreateTask) {
				return errors.New("invalid task title")
			}
			available[id] = true
		case *pb.WorkflowStep_CreateReminder:
			r := value.CreateReminder
			if !taskactions.ValidTitle(r.GetTitle()) || r.GetDelayMinutes() < 0 || r.GetDelayMinutes() > workflowMaxSeconds/60 {
				return errors.New("invalid reminder title or delay")
			}
			if r.GetCreateTask() {
				available[id] = true
			}
		case *pb.WorkflowStep_WaitSeconds:
			if value.WaitSeconds < 1 || value.WaitSeconds > workflowMaxSeconds {
				return errors.New("wait must be between one second and thirty days")
			}
		case *pb.WorkflowStep_Branch:
			b := value.Branch
			if len(b.GetThenSteps()) == 0 && len(b.GetElseSteps()) == 0 {
				return errors.New("branch needs at least one step")
			}
			remaining := workflowMaxSteps
			if err := validateWorkflowCondition(b.GetCondition(), available, &remaining, 1); err != nil {
				return err
			}
			if err := validateWorkflowSteps(b.GetThenSteps(), maps.Clone(available), seen, depth+1); err != nil {
				return err
			}
			if err := validateWorkflowSteps(b.GetElseSteps(), maps.Clone(available), seen, depth+1); err != nil {
				return err
			}
		default:
			return errors.New("step needs an action or condition")
		}
	}
	return nil
}

func validateWorkflowCondition(c *pb.WorkflowCondition, available map[string]bool, remaining *int, depth int) error {
	if *remaining < 1 || depth > workflowMaxDepth {
		return errors.New("too many nested conditions")
	}
	*remaining = *remaining - 1
	switch value := c.GetKind().(type) {
	case *pb.WorkflowCondition_Group:
		if len(value.Group.GetConditions()) == 0 {
			return errors.New("condition group needs at least one condition")
		}
		for _, next := range value.Group.GetConditions() {
			if err := validateWorkflowCondition(next, available, remaining, depth+1); err != nil {
				return err
			}
		}
	case *pb.WorkflowCondition_Task:
		return validateWorkflowTaskCondition(value.Task, available)
	default:
		return errors.New("condition needs a task or group")
	}
	return nil
}

func validateWorkflowTaskCondition(t *pb.WorkflowTaskCondition, available map[string]bool) error {
	if !automationevents.ValidStatus(t.GetStatus()) {
		return errors.New("invalid task status condition")
	}
	if t.GetReminderId() < 0 {
		return errors.New("invalid task condition reminder id")
	}
	sources := 0
	for _, selected := range []bool{t.GetText() != "", t.GetCreatedByStep() != "", t.GetTaskId() != "", t.GetReminderId() > 0} {
		if selected {
			sources++
		}
	}
	if sources != 1 {
		return errors.New("task condition must select one source")
	}
	date, stepID := t.GetDate(), t.GetCreatedByStep()
	switch {
	case stepID != "":
		if !available[stepID] {
			return errors.New("task condition references a step that is not always executed earlier")
		}
		if date != "" {
			return errors.New("task condition must select one source")
		}
	case t.GetTaskId() != "":
		if !validWorkflowUUID(t.GetTaskId()) || !validWorkflowDate(date) {
			return errors.New("invalid task condition id or date")
		}
	case t.GetReminderId() > 0:
		if !validWorkflowDate(date) {
			return errors.New("invalid task condition occurrence date")
		}
	default:
		if !taskactions.ValidTitle(t.GetText()) || (date != "" && !validWorkflowDate(date)) {
			return errors.New("invalid task condition title or date")
		}
	}
	return nil
}
