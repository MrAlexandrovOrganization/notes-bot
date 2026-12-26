package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"notes-bot/core/features"
	"notes-bot/internal/automationevents"
	"notes-bot/internal/taskidentity"
	pb "notes-bot/proto/automation/v1"
	notespb "notes-bot/proto/notes"
)

func TestReminderTaskIdentitySurvivesRetriesAndStatusChanges(t *testing.T) {
	setupNotesEnv(t)
	ctx := t.Context()
	notes := &realNoteStore{}
	tasks := &realTaskStore{emitEvents: true}
	srv := NewNotesServer(nil, notes, nil, tasks)
	req := &notespb.AddTaskOnceRequest{
		Date: "12-Nov-2026", TaskText: "Pay recurring bill", OperationId: "reminder:42:1", ReminderId: 42,
	}
	require.NoError(t, notes.EnsureNote(ctx, req.Date))
	require.NoError(t, tasks.AddTask(ctx, req.Date, req.TaskText))
	_, err := srv.AddReminderTaskOnce(ctx, req)
	require.NoError(t, err)
	id := automationevents.ReminderTaskID(req.OperationId)
	later := proto.Clone(req).(*notespb.AddTaskOnceRequest)
	later.OperationId = "reminder:42:2"
	_, err = srv.AddReminderTaskOnce(ctx, later)
	require.NoError(t, err)

	statusRequest := &notespb.SetTaskStatusRequest{
		Date: req.Date, TaskId: id, TaskIndex: -1, Status: notespb.TaskStatus_TASK_STATUS_COMPLETED,
	}
	_, err = srv.SetTaskStatus(ctx, statusRequest)
	require.NoError(t, err)
	_, err = srv.AddReminderTaskOnce(ctx, req)
	require.NoError(t, err)
	_, err = srv.SetTaskStatus(ctx, statusRequest)
	require.NoError(t, err)

	wrongReminder := proto.Clone(req).(*notespb.AddTaskOnceRequest)
	wrongReminder.ReminderId++
	_, err = srv.AddReminderTaskOnce(ctx, wrongReminder)
	require.Equal(t, codes.AlreadyExists, status.Code(err))
	wrongReminder.ReminderId = 0
	_, err = srv.AddReminderTaskOnce(ctx, wrongReminder)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = srv.AddTaskOnce(ctx, wrongReminder)
	require.Equal(t, codes.AlreadyExists, status.Code(err))

	list, err := srv.GetTasks(ctx, &notespb.DateRequest{Date: req.Date})
	require.NoError(t, err)
	require.Len(t, list.Tasks, 3)
	require.Equal(t, notespb.TaskState_TASK_STATE_PENDING, list.Tasks[0].State)
	require.Equal(t, id, list.Tasks[1].Id)
	require.Equal(t, req.ReminderId, list.Tasks[1].GetReminderId())
	require.Equal(t, req.Date, list.Tasks[1].GetGeneratedTaskDate())
	require.Equal(t, req.TaskText, list.Tasks[1].Text)
	require.Equal(t, notespb.TaskState_TASK_STATE_COMPLETED, list.Tasks[1].State)
	require.NotEqual(t, id, list.Tasks[2].Id)
	require.Equal(t, notespb.TaskState_TASK_STATE_PENDING, list.Tasks[2].State)
	note, err := srv.GetNote(ctx, &notespb.DateRequest{Date: req.Date})
	require.NoError(t, err)
	require.NotContains(t, note.Content, taskidentity.TaskMarkerPrefix)

	require.NoError(t, tasks.SetTaskStatus(ctx, req.Date, 1, features.TaskStatePending))
	_, err = srv.SetTaskStatus(ctx, statusRequest)
	require.NoError(t, err)
	events, err := (&TaskEventsServer{Enabled: true}).ReadEvents(ctx, &pb.ReadEventsRequest{})
	require.NoError(t, err)
	require.Len(t, events.Events, 3)
	for i, event := range events.Events {
		change := event.GetTaskStatusChanged()
		require.Equal(t, id, change.TaskId)
		require.Equal(t, req.ReminderId, change.ReminderId)
		require.Equal(t, req.Date, change.GeneratedTaskDate)
		require.EqualValues(t, i+1, change.Revision)
	}
	statusRequest.TaskId = uuid.NewString()
	_, err = srv.SetTaskStatus(ctx, statusRequest)
	require.Equal(t, codes.NotFound, status.Code(err))
}

func TestLegacyReminderTaskRetryKeepsOriginalIdentity(t *testing.T) {
	daily := setupNotesEnv(t)
	ctx := t.Context()
	notes := &realNoteStore{}
	tasks := &realTaskStore{emitEvents: true}
	srv := NewNotesServer(nil, notes, nil, tasks)
	req := &notespb.AddTaskOnceRequest{
		Date: "12-Nov-2026", TaskText: "Existing reminder task", OperationId: "reminder:42:legacy", ReminderId: 42,
	}
	id := automationevents.ReminderTaskID(req.OperationId)
	legacyText := req.TaskText + " <!-- notes-bot:task:" + id + ":0:-:reminder:42 -->"
	err := notes.applyDailyOperation(ctx, req.Date, req.TaskText, req.OperationId, "reminder-task\x0042\x00", func(_, content string) (string, error) {
		return features.AddTaskContent(ctx, content, legacyText)
	})
	require.NoError(t, err)
	path := filepath.Join(daily, req.Date+".md")
	before, err := os.ReadFile(path)
	require.NoError(t, err)
	_, err = srv.AddReminderTaskOnce(ctx, req)
	require.NoError(t, err)
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, before, after)
	require.NoError(t, tasks.SetTaskStatusByID(ctx, req.Date, id, features.TaskStateCompleted))
	batch, err := (&TaskEventsServer{Enabled: true}).ReadEvents(ctx, &pb.ReadEventsRequest{})
	require.NoError(t, err)
	require.Len(t, batch.Events, 1)
	change := batch.Events[0].GetTaskStatusChanged()
	require.Equal(t, id, change.TaskId)
	require.Equal(t, req.ReminderId, change.ReminderId)
	require.Empty(t, change.GeneratedTaskDate)
}

func TestAutomationTaskOriginSurvivesRetryAndMove(t *testing.T) {
	daily := setupNotesEnv(t)
	ctx := t.Context()
	notes := &realNoteStore{}
	tasks := &realTaskStore{emitEvents: true}
	srv := NewNotesServer(nil, notes, nil, tasks)
	req := &notespb.AddTaskOnceRequest{
		Date: "12-Nov-2026", TaskText: "Follow-up", OperationId: "automation:42:1", AutomationRuleId: 42,
	}
	_, err := srv.AddTaskOnce(ctx, req)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = srv.AddAutomationTaskOnce(ctx, req)
	require.NoError(t, err)
	_, err = srv.AddAutomationTaskOnce(ctx, req)
	require.NoError(t, err)
	changed := proto.Clone(req).(*notespb.AddTaskOnceRequest)
	changed.AutomationRuleId++
	_, err = srv.AddAutomationTaskOnce(ctx, changed)
	require.Equal(t, codes.AlreadyExists, status.Code(err))
	changed.ReminderId = 7
	_, err = srv.AddAutomationTaskOnce(ctx, changed)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = srv.AddReminderTaskOnce(ctx, changed)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	changed.ReminderId = 0
	changed.AutomationRuleId = 0
	_, err = srv.AddAutomationTaskOnce(ctx, changed)
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	from := filepath.Join(daily, req.Date+".md")
	raw, err := os.ReadFile(from)
	require.NoError(t, err)
	parsed := features.ParseTasks(ctx, string(raw))
	require.Len(t, parsed, 1)
	id := automationevents.AutomationTaskID(req.OperationId)
	require.Equal(t, id, parsed[0].ID)
	require.Equal(t, req.Date, parsed[0].GeneratedTaskDate)
	newDate := "13-Nov-2026"
	require.NoError(t, notes.EnsureNote(ctx, newDate))
	to := filepath.Join(daily, newDate+".md")
	newNote, err := os.ReadFile(to)
	require.NoError(t, err)
	lines := strings.Split(string(raw), "\n")
	i := parsed[0].LineNumber - 1
	moved, err := features.AddTaskContent(ctx, string(newNote), strings.TrimPrefix(lines[i], "- [?] "))
	require.NoError(t, err)
	require.NoError(t, writeFileAtomic(from, []byte(strings.Join(append(lines[:i], lines[i+1:]...), "\n")), 0644))
	require.NoError(t, writeFileAtomic(to, []byte(moved), 0644))
	require.NoError(t, tasks.SetTaskStatusByID(ctx, newDate, id, features.TaskStateCompleted))
	batch, err := (&TaskEventsServer{Enabled: true}).ReadEvents(ctx, &pb.ReadEventsRequest{})
	require.NoError(t, err)
	require.Len(t, batch.Events, 1)
	change := batch.Events[0].GetTaskStatusChanged()
	require.Equal(t, newDate, change.Date)
	require.Equal(t, req.Date, change.GeneratedTaskDate)
	require.Equal(t, id, change.TaskId)
	require.Equal(t, req.AutomationRuleId, change.AutomationRuleId)
	require.Zero(t, change.ReminderId)

	visible, err := srv.GetNote(ctx, &notespb.DateRequest{Date: newDate})
	require.NoError(t, err)
	require.NotContains(t, visible.Content, taskidentity.TaskMarkerPrefix)
}

func TestTaskEventsIdentityAndAcknowledgement(t *testing.T) {
	daily := setupNotesEnv(t)
	ctx := t.Context()
	date := "12-Nov-2026"
	notes := &realNoteStore{}
	tasks := &realTaskStore{emitEvents: true}
	require.NoError(t, notes.EnsureNote(ctx, date))
	require.NoError(t, tasks.AddTask(ctx, date, "Synthetic <task>"))
	tracked, err := tasks.TrackTask(ctx, date, 0, "Synthetic <task>")
	require.NoError(t, err)
	require.NotEmpty(t, tracked.ID)
	again, err := tasks.TrackTask(ctx, date, 0, "Synthetic <task>")
	require.NoError(t, err)
	require.Equal(t, tracked.ID, again.ID)
	require.NoError(t, tasks.SetTaskStatus(ctx, date, 0, features.TaskStateCompleted))
	path := filepath.Join(daily, date+".md")
	first, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NoError(t, tasks.SetTaskStatus(ctx, date, 0, features.TaskStateCompleted))
	second, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, first, second)
	require.NoError(t, tasks.AddTask(ctx, date, "Other task"))
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	lines := strings.Split(string(content), "\n")
	parsed := features.ParseTasks(ctx, string(content))
	i, j := parsed[0].LineNumber-1, parsed[1].LineNumber-1
	lines[i], lines[j] = lines[j], lines[i]
	require.NoError(t, writeFileAtomic(path, []byte(strings.Join(lines, "\n")), 0644))
	require.NoError(t, tasks.SetTaskStatus(ctx, date, 1, features.TaskStateRejected))
	server := &TaskEventsServer{Enabled: true}
	batch, err := server.ReadEvents(ctx, &pb.ReadEventsRequest{})
	require.NoError(t, err)
	require.Len(t, batch.Events, 2)
	for i, e := range batch.Events {
		require.Equal(t, tracked.ID, e.GetTaskStatusChanged().TaskId)
		require.EqualValues(t, i+1, e.GetTaskStatusChanged().Revision)
		require.Equal(t, "Synthetic <task>", e.GetTaskStatusChanged().Title)
	}
	changed := proto.Clone(batch.Events[0]).(*pb.Event)
	changed.GetTaskStatusChanged().Title = "changed"
	_, err = server.AckEvent(ctx, &pb.AckEventRequest{Event: changed})
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	for _, e := range batch.Events {
		_, err = server.AckEvent(ctx, &pb.AckEventRequest{Event: e})
		require.NoError(t, err)
		_, err = server.AckEvent(ctx, &pb.AckEventRequest{Event: e})
		require.NoError(t, err)
	}
	empty, err := server.ReadEvents(ctx, &pb.ReadEventsRequest{})
	require.NoError(t, err)
	require.Empty(t, empty.Events)
}
func TestTaskEventRecoveryBeforeAndAfterFileCommit(t *testing.T) {
	for _, applied := range []bool{false, true} {
		t.Run(map[bool]string{false: "before-write", true: "after-write"}[applied], func(t *testing.T) {
			daily := setupNotesEnv(t)
			ctx := t.Context()
			date := "12-Nov-2026"
			notes := &realNoteStore{}
			tasks := &realTaskStore{emitEvents: true}
			require.NoError(t, notes.EnsureNote(ctx, date))
			const title = "Recoverable task"
			if applied {
				require.NoError(t, tasks.AddTaskOnce(ctx, date, title, "recover-automation-1", taskidentity.Identity{Origin: taskidentity.Origin{AutomationRuleID: 8}}))
			} else {
				require.NoError(t, tasks.AddTask(ctx, date, title))
			}
			task, err := tasks.TrackTask(ctx, date, 0, "Recoverable task")
			require.NoError(t, err)
			path := filepath.Join(daily, date+".md")
			before, err := os.ReadFile(path)
			require.NoError(t, err)
			event := &pb.Event{
				Id: uuid.NewString(), Source: automationevents.CoreSource, Type: automationevents.TaskStatusChangedType,
				Subject: automationevents.Subject(date, task.ID), OccurredAt: timestamppb.Now(),
				Data: &pb.Event_TaskStatusChanged{TaskStatusChanged: &pb.TaskStatusChanged{
					Date: date, TaskId: task.ID, Title: task.Text, Before: pb.TaskStatus_TASK_STATUS_PENDING,
					After: pb.TaskStatus_TASK_STATUS_COMPLETED, Revision: 1,
					AutomationRuleId: task.AutomationRuleID, GeneratedTaskDate: task.GeneratedTaskDate,
				}},
			}
			after, err := features.SetTaskStatusContent(ctx, string(before), 0, features.TaskStateCompleted)
			require.NoError(t, err)
			after = markTask(after, task, task.ID, 1, event.Id)
			eventJSON, err := protojson.Marshal(event)
			require.NoError(t, err)
			raw, err := json.Marshal(taskIntent{BeforeHash: taskContentHash(before), AfterHash: taskContentHash([]byte(after)), Event: eventJSON})
			require.NoError(t, err)
			require.NoError(t, writeFileAtomic(taskIntentPath(path), raw, 0600))
			if applied {
				require.NoError(t, writeFileAtomic(path, []byte(after), 0644))
				require.NoError(t, notes.AppendToNote(ctx, date, "Concurrent ordinary append"))
			}
			server := &TaskEventsServer{Enabled: true}
			batch, err := server.ReadEvents(ctx, &pb.ReadEventsRequest{})
			require.NoError(t, err)
			if applied {
				require.Len(t, batch.Events, 1)
				require.True(t, proto.Equal(event, batch.Events[0]))
			} else {
				require.Empty(t, batch.Events)
			}
			_, err = os.Stat(taskIntentPath(path))
			require.True(t, os.IsNotExist(err))
		})
	}
}
func TestConcurrentTaskChangesPublishEachTransition(t *testing.T) {
	setupNotesEnv(t)
	ctx := t.Context()
	date := "12-Nov-2026"
	notes := &realNoteStore{}
	tasks := &realTaskStore{emitEvents: true}
	require.NoError(t, notes.EnsureNote(ctx, date))
	require.NoError(t, tasks.AddTask(ctx, date, "Concurrent task"))
	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Go(func() { errs <- tasks.ToggleTask(ctx, date, 0) })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	batch, err := (&TaskEventsServer{Enabled: true}).ReadEvents(ctx, &pb.ReadEventsRequest{})
	require.NoError(t, err)
	require.Len(t, batch.Events, 12)
	seen := map[string]bool{}
	for i, e := range batch.Events {
		require.EqualValues(t, i+1, e.GetTaskStatusChanged().Revision)
		require.False(t, seen[e.Id])
		seen[e.Id] = true
	}
}
func TestTrackTaskRejectsStaleSelection(t *testing.T) {
	daily := setupNotesEnv(t)
	ctx := t.Context()
	notes := &realNoteStore{}
	tasks := &realTaskStore{emitEvents: true}
	date := "12-Nov-2026"
	require.NoError(t, notes.EnsureNote(ctx, date))
	require.NoError(t, tasks.AddTask(ctx, date, "Task"))
	path := filepath.Join(daily, date+".md")
	before, err := os.ReadFile(path)
	require.NoError(t, err)
	_, err = tasks.TrackTask(ctx, date, 0, "Different task")
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, before, after)
}

func TestTrackedTaskPreservesCRLFAndIdentity(t *testing.T) {
	daily := setupNotesEnv(t)
	const day = "19-Nov-2026"
	const id = "21111111-1111-4111-8111-111111111111"
	const title = "Task - [ ] sample"
	path := filepath.Join(daily, day+".md")
	row := taskidentity.WithTaskIdentity("\t- [?] "+title, taskidentity.Identity{ID: id})
	src := "---\r\nОценка: 7\r\n---\r\n" + row + "\r\n---\r\nBody\r\n"
	require.NoError(t, os.WriteFile(path, []byte(src), 0600))
	store := &realTaskStore{emitEvents: true}
	for i, state := range []features.TaskState{features.TaskStateCompleted, features.TaskStateRejected, features.TaskStatePending} {
		require.NoError(t, store.changeTrackedTask(t.Context(), day, 0, id, &state))
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		content := string(data)
		require.Equal(t, 6, strings.Count(content, "\r\n"))
		require.NotContains(t, strings.ReplaceAll(content, "\r\n", ""), "\r")
		require.Equal(t, 1, strings.Count(content, taskidentity.TaskMarkerPrefix))
		require.NotContains(t, taskidentity.Visible(content), taskidentity.TaskMarkerPrefix)
		require.Contains(t, content, "\r\n\t- [")
		tasks := features.ParseTasks(t.Context(), content)
		require.Len(t, tasks, 1)
		require.Equal(t, id, tasks[0].ID)
		require.Equal(t, uint64(i+1), tasks[0].Revision)
		require.Equal(t, title, tasks[0].Text)
		require.Equal(t, state, tasks[0].State)
	}
}
