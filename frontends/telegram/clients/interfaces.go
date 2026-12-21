package clients

import (
	"context"
	"io"

	notespb "notes-bot/proto/notes"
	pb "notes-bot/proto/notifications"
)

// CoreService is the interface for the core notes gRPC service.
type CoreService interface {
	GetTodayDate(ctx context.Context) (string, error)
	GetExistingDates(ctx context.Context) ([]string, error)
	EnsureNote(ctx context.Context, date string) (bool, error)
	GetNote(ctx context.Context, date string) (string, error)
	GetRating(ctx context.Context, date string) (int, bool, error)
	UpdateRating(ctx context.Context, date string, rating int) (bool, error)
	GetTasks(ctx context.Context, date string) ([]*Task, error)
	ToggleTask(ctx context.Context, date string, taskIndex int) (bool, error)
	SetTaskStatus(ctx context.Context, date string, taskIndex int, state notespb.TaskState) (bool, error)
	AddTask(ctx context.Context, date, taskText string) (bool, error)
	AppendToNote(ctx context.Context, date, text string) (bool, error)
	AppendToNoteByPath(ctx context.Context, relpath, text string) (bool, error)
	ListDirectory(ctx context.Context, relpath string) ([]DirEntry, error)
	GetNoteByPath(ctx context.Context, relpath string) (string, error)
}

// SearchService is the interface for the search gRPC service.
type SearchService interface {
	FindNotes(ctx context.Context, query string, limit int, options SearchOptions) ([]*SearchHit, error)
	SearchByName(ctx context.Context, query string, limit int) ([]*SearchHit, error)
	SearchByContent(ctx context.Context, query string, limit int) ([]*SearchHit, error)
	SearchSemantic(ctx context.Context, query string, limit int) ([]*SearchHit, error)
	SearchHybrid(ctx context.Context, query string, limit int, options SearchOptions) ([]*SearchHit, error)
	SearchProfiles(ctx context.Context, query string, limit int, options SearchOptions) ([]*SearchHit, error)
	AskNotes(ctx context.Context, question, currentDateTime string, options SearchOptions) (*AskNotesResult, error)
	GetNoteByID(ctx context.Context, id int64) (*SearchNote, error)
}

// NotificationsService is the interface for the notifications gRPC service.
type NotificationsService interface {
	CreateReminder(ctx context.Context, userID int64, title, scheduleType string, scheduleParams *pb.ScheduleParams, createTask bool) (*ReminderInfo, error)
	CreateReminderOnce(context.Context, *pb.CreateReminderOnceRequest) (*ReminderInfo, error)
	UpdateReminder(context.Context, *pb.UpdateReminderRequest) (*ReminderInfo, error)
	PostponeReminderUntil(context.Context, *pb.PostponeReminderUntilRequest) (*ReminderInfo, error)
	ListReminders(ctx context.Context, userID int64) ([]*ReminderInfo, error)
	GetReminder(ctx context.Context, reminderID, userID int64) (*ReminderInfo, error)
	DeleteReminder(ctx context.Context, reminderID, userID int64) (bool, error)
	PostponeReminder(ctx context.Context, reminderID, userID int64, postponeMinutes int32) (*ReminderInfo, error)
}

// WhisperService is the interface for the whisper transcription gRPC service.
type WhisperService interface {
	Submit(ctx context.Context, r io.Reader, format, preset string) (jobID string, queuePosition int, err error)
	GetStatus(ctx context.Context, jobID string) (*JobResult, error)
	Cancel(ctx context.Context, jobID string) (bool, error)
}

// DurableWhisperService is required by the resumable voice pipeline.
type DurableWhisperService interface {
	WhisperService
	SubmitOnce(context.Context, io.Reader, string, string, string) (string, int, error)
	Ack(context.Context, string) (bool, error)
}

type IdempotentNoteService interface {
	AppendToNoteOnce(context.Context, string, string, string) (bool, error)
}

type IdempotentTaskService interface {
	AddTaskOnce(context.Context, string, string, string, string) (bool, error)
}

type DeleteTaskService interface {
	DeleteTask(context.Context, string, int, string, string, string) (bool, error)
}

type IdempotentNoteByPathService interface {
	AppendToNoteByPathOnce(context.Context, string, string, string) (bool, error)
}

type VoiceRecordingService interface {
	StoreVoiceRecording(context.Context, *notespb.VoiceRecording, io.Reader) (string, error)
}

// Ensure concrete types satisfy their interfaces at compile time.
var _ CoreService = (*CoreClient)(nil)
var _ VoiceRecordingService = (*CoreClient)(nil)
var _ NotificationsService = (*NotificationsClient)(nil)
var _ WhisperService = (*WhisperClient)(nil)
var _ SearchService = (*SearchClient)(nil)

// TrackedTaskService binds automation rules to a stable identity under Core's note lock.
type TrackedTaskService interface {
	TrackTask(context.Context, string, int, string) (*Task, error)
}

// IdentifiedTaskService changes a task's status by ID under Core's note lock.
type IdentifiedTaskService interface {
	CompleteTaskByID(ctx context.Context, date, taskID string) (bool, error)
}
