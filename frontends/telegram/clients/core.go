package clients

import (
	"context"
	"fmt"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	"notes-bot/internal/grpcutil"
	pb "notes-bot/proto/notes"
)

type Task struct {
	Revision          string `json:"-"`
	ID                string
	Text              string
	State             pb.TaskState
	Completed         bool // Deprecated: use State instead
	Index             int
	LineNumber        int
	ReminderID        int64
	GeneratedTaskDate string
}

type CoreClient struct {
	conn *grpc.ClientConn
	stub pb.NotesServiceClient
}

func NewCoreClient(host, port string) (*CoreClient, error) {
	conn, err := grpcutil.Dial(host, port)
	if err != nil {
		return nil, fmt.Errorf("dial core: %w", err)
	}
	return &CoreClient{conn: conn, stub: pb.NewNotesServiceClient(conn)}, nil
}

func (c *CoreClient) Close() {
	c.conn.Close()
}

func (c *CoreClient) GetTodayDate(ctx context.Context) (string, error) {
	resp, err := c.stub.GetTodayDate(ctx, &emptypb.Empty{})
	if err != nil {
		return "", err
	}
	return resp.Date, nil
}

func (c *CoreClient) GetExistingDates(ctx context.Context) ([]string, error) {
	resp, err := c.stub.GetExistingDates(ctx, &emptypb.Empty{})
	if err != nil {
		return nil, err
	}
	return resp.Dates, nil
}

func (c *CoreClient) EnsureNote(ctx context.Context, date string) (bool, error) {
	resp, err := c.stub.EnsureNote(ctx, &pb.DateRequest{Date: date})
	if err != nil {
		return false, err
	}
	return resp.Success, nil
}

func (c *CoreClient) GetNote(ctx context.Context, date string) (string, error) {
	resp, err := c.stub.GetNote(ctx, &pb.DateRequest{Date: date})
	if err != nil {
		if st, ok := status.FromError(err); ok && st.Code() == codes.NotFound {
			return "", nil
		}
		return "", err
	}
	return resp.Content, nil
}

func (c *CoreClient) GetRating(ctx context.Context, date string) (int, bool, error) {
	resp, err := c.stub.GetRating(ctx, &pb.DateRequest{Date: date})
	if err != nil {
		return 0, false, err
	}
	return int(resp.Rating), resp.HasRating, nil
}

func (c *CoreClient) UpdateRating(ctx context.Context, date string, rating int) (bool, error) {
	resp, err := c.stub.UpdateRating(ctx, &pb.UpdateRatingRequest{Date: date, Rating: int32(rating)})
	if err != nil {
		return false, err
	}
	return resp.Success, nil
}

func (c *CoreClient) GetTasks(ctx context.Context, date string) ([]*Task, error) {
	resp, err := c.stub.GetTasks(ctx, &pb.DateRequest{Date: date})
	if err != nil {
		return nil, err
	}
	tasks := make([]*Task, len(resp.Tasks))
	for i, t := range resp.Tasks {
		tasks[i] = taskFromProto(t)
		tasks[i].Revision = resp.GetContentHash()
	}
	return tasks, nil
}

func (c *CoreClient) ToggleTask(ctx context.Context, date string, taskIndex int) (bool, error) {
	resp, err := c.stub.ToggleTask(ctx, &pb.ToggleTaskRequest{Date: date, TaskIndex: int32(taskIndex)})
	if err != nil {
		return false, err
	}
	return resp.Success, nil
}

func (c *CoreClient) SetTaskStatus(ctx context.Context, date string, taskIndex int, state pb.TaskState) (bool, error) {
	var status pb.TaskStatus
	switch state {
	case pb.TaskState_TASK_STATE_PENDING:
		status = pb.TaskStatus_TASK_STATUS_PENDING
	case pb.TaskState_TASK_STATE_COMPLETED:
		status = pb.TaskStatus_TASK_STATUS_COMPLETED
	case pb.TaskState_TASK_STATE_INCOMPLETE:
		status = pb.TaskStatus_TASK_STATUS_REJECTED
	}
	resp, err := c.stub.SetTaskStatus(ctx, &pb.SetTaskStatusRequest{Date: date, TaskIndex: int32(taskIndex), Status: status})
	if err != nil {
		return false, err
	}
	return resp.Success, nil
}

func (c *CoreClient) CompleteTaskByID(ctx context.Context, date, taskID string) (bool, error) {
	resp, err := c.stub.SetTaskStatus(ctx, &pb.SetTaskStatusRequest{
		Date: date, TaskIndex: -1, TaskId: taskID, Status: pb.TaskStatus_TASK_STATUS_COMPLETED,
	})
	return resp.GetSuccess(), err
}

func (c *CoreClient) AddTask(ctx context.Context, date, taskText string) (bool, error) {
	resp, err := c.stub.AddTask(ctx, &pb.AddTaskRequest{Date: date, TaskText: taskText})
	if err != nil {
		return false, err
	}
	return resp.Success, nil
}

func (c *CoreClient) DeleteTask(ctx context.Context, date string, index int, text, id, hash string) (bool, error) {
	resp, err := c.stub.DeleteTask(ctx, &pb.DeleteTaskRequest{Date: date, TaskIndex: int32(index), ExpectedText: text, TaskId: id, ExpectedContentHash: hash})
	if err != nil {
		return false, err
	}
	return resp.GetSuccess(), nil
}

func (c *CoreClient) AddTaskOnce(ctx context.Context, date, taskText, operationID, taskID string) (bool, error) {
	resp, err := c.stub.AddTaskOnce(ctx, &pb.AddTaskOnceRequest{Date: date, TaskText: taskText, OperationId: operationID, TaskId: taskID})
	if err != nil {
		return false, err
	}
	return resp.Success, nil
}

func (c *CoreClient) AppendToNote(ctx context.Context, date, text string) (bool, error) {
	resp, err := c.stub.AppendToNote(ctx, &pb.AppendRequest{Date: date, Text: text})
	if err != nil {
		return false, err
	}
	return resp.Success, nil
}

// AppendToNoteOnce retries the same operation without appending a second copy.
func (c *CoreClient) AppendToNoteOnce(ctx context.Context, date, text, operationID string) (bool, error) {
	if operationID == "" {
		return false, fmt.Errorf("append operation ID is required")
	}
	resp, err := c.stub.AppendToNote(ctx, &pb.AppendRequest{Date: date, Text: text, OperationId: &operationID})
	if err != nil {
		return false, err
	}
	return resp.Success, nil
}

func (c *CoreClient) AppendToNoteByPath(ctx context.Context, relpath, text string) (bool, error) {
	resp, err := c.stub.AppendToNoteByPath(ctx, &pb.AppendByPathRequest{Relpath: relpath, Text: text})
	if err != nil {
		return false, err
	}
	return resp.Success, nil
}

func (c *CoreClient) AppendToNoteByPathOnce(ctx context.Context, relpath, text, operationID string) (bool, error) {
	if operationID == "" {
		return false, fmt.Errorf("append operation ID is required")
	}
	resp, err := c.stub.AppendToNoteByPath(ctx, &pb.AppendByPathRequest{Relpath: relpath, Text: text, OperationId: &operationID})
	if err != nil {
		return false, err
	}
	return resp.Success, nil
}

type DirEntry struct {
	Name    string
	Relpath string
	IsDir   bool
}

func (c *CoreClient) ListDirectory(ctx context.Context, relpath string) ([]DirEntry, error) {
	resp, err := c.stub.ListDirectory(ctx, &pb.ListDirectoryRequest{Relpath: relpath})
	if err != nil {
		return nil, err
	}
	entries := make([]DirEntry, len(resp.Entries))
	for i, e := range resp.Entries {
		entries[i] = DirEntry{
			Name:    e.Name,
			Relpath: e.Relpath,
			IsDir:   e.IsDir,
		}
	}
	return entries, nil
}

func (c *CoreClient) GetNoteByPath(ctx context.Context, relpath string) (string, error) {
	resp, err := c.stub.GetNoteByPath(ctx, &pb.GetNoteByPathRequest{Relpath: relpath})
	if err != nil {
		if st, ok := status.FromError(err); ok && st.Code() == codes.NotFound {
			return "", nil
		}
		return "", err
	}
	return resp.Content, nil
}

type NoteEditService interface {
	ReadNoteEdit(context.Context, *pb.NoteEditTarget) (*pb.ReadMarkdownResponse, error)
	SaveNoteEdit(context.Context, *pb.SaveNoteEditRequest) (*pb.ReadMarkdownResponse, error)
}

func (c *CoreClient) ReadNoteEdit(ctx context.Context, target *pb.NoteEditTarget) (*pb.ReadMarkdownResponse, error) {
	return c.stub.ReadNoteEdit(ctx, target)
}

func (c *CoreClient) SaveNoteEdit(ctx context.Context, req *pb.SaveNoteEditRequest) (*pb.ReadMarkdownResponse, error) {
	return c.stub.SaveNoteEdit(ctx, req)
}

func (c *CoreClient) TrackTask(ctx context.Context, date string, index int, expected string) (*Task, error) {
	out, err := c.stub.TrackTask(ctx, &pb.TrackTaskRequest{Date: date, TaskIndex: int32(index), ExpectedText: expected})
	if err != nil {
		return nil, err
	}
	return taskFromProto(out.GetTask()), nil
}

func taskFromProto(t *pb.Task) *Task {
	if t == nil {
		return nil
	}
	return &Task{
		ID: t.Id, Text: t.Text, State: t.State, Completed: t.State == pb.TaskState_TASK_STATE_COMPLETED,
		Index: int(t.Index), LineNumber: int(t.LineNumber),
		ReminderID: t.ReminderId, GeneratedTaskDate: t.GeneratedTaskDate,
	}
}

type NoteImageReader interface {
	ReadNoteImage(context.Context, string, string) (*pb.ReadNoteImageResponse, error)
}

func (c *CoreClient) ReadNoteImage(ctx context.Context, note, ref string) (*pb.ReadNoteImageResponse, error) {
	return c.stub.ReadNoteImage(ctx, &pb.ReadNoteImageRequest{Note: note, Reference: ref})
}
