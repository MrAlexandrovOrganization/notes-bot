package webapp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	"notes-bot/frontends/telegram/clients"
	"notes-bot/frontends/web/views"
	pb "notes-bot/proto/automation/v1"
)

type webWorkflowClient struct {
	pb.WorkflowsServiceClient
	workflow *pb.Workflow
	save     *pb.SaveWorkflowRequest
	saveErr  error
	deleted  *pb.DeleteWorkflowRequest
}

func (c *webWorkflowClient) ListWorkflows(_ context.Context, _ *pb.ListWorkflowsRequest, _ ...grpc.CallOption) (*pb.ListWorkflowsResponse, error) {
	return &pb.ListWorkflowsResponse{Workflows: []*pb.Workflow{c.workflow}}, nil
}

func (*webWorkflowClient) ListWorkflowRuns(_ context.Context, _ *pb.ListWorkflowRunsRequest, _ ...grpc.CallOption) (*pb.ListWorkflowRunsResponse, error) {
	return &pb.ListWorkflowRunsResponse{Runs: []*pb.WorkflowRun{{WorkflowName: "Проверить покупки", Status: "completed"}}}, nil
}

func (*webWorkflowClient) ListWorkflowPlaces(_ context.Context, _ *pb.ListWorkflowPlacesRequest, _ ...grpc.CallOption) (*pb.ListWorkflowPlacesResponse, error) {
	return &pb.ListWorkflowPlacesResponse{Places: []*pb.WorkflowPlace{{Id: uuid.NewString(), Name: "Магазин"}}}, nil
}

func (c *webWorkflowClient) SaveWorkflow(_ context.Context, req *pb.SaveWorkflowRequest, _ ...grpc.CallOption) (*pb.Workflow, error) {
	c.save = req
	return req.Workflow, c.saveErr
}

func (c *webWorkflowClient) DeleteWorkflow(_ context.Context, req *pb.DeleteWorkflowRequest, _ ...grpc.CallOption) (*emptypb.Empty, error) {
	c.deleted = req
	return &emptypb.Empty{}, nil
}

func TestWebWorkflowEditorKeepsDraftAndRestrictsTaskLookup(t *testing.T) {
	a := testApp(t)
	a.Cfg.RootID = 101
	base := newFakeCore()
	base.todayDate = "02-Dec-2026"
	task := &clients.Task{ID: uuid.NewString(), Text: "Купить продукты", Index: 3}
	base.tasks[base.todayDate] = []*clients.Task{{Text: task.Text, Index: task.Index}}
	a.Core = &webAutomationCore{fakeCore: base, task: task}
	client := &webWorkflowClient{workflow: &pb.Workflow{Id: 7, Revision: 2, Name: "<Список покупок>", Enabled: true}}
	a.Workflows, a.Automations = client, &webAutomationClient{}
	router := a.NewRouter()
	request := func(method, path string, form url.Values, origin string, authenticated bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if authenticated {
			r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: a.signSession(newSessionID(), time.Now().Add(time.Hour))})
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}

	page := request(http.MethodGet, "/automations", nil, "", true)
	require.Equal(t, http.StatusOK, page.Code)
	require.Contains(t, page.Body.String(), "&lt;Список покупок&gt;")
	require.Contains(t, page.Body.String(), "Выполнено")
	require.Contains(t, page.Body.String(), "/automations?legacy=1")
	_, tabs, found := strings.Cut(page.Body.String(), `<nav class="notes-tabs"`)
	require.True(t, found)
	tabs, _, found = strings.Cut(tabs, "</nav>")
	require.True(t, found)
	for _, tab := range []string{`href="/day"`, `href="/english"`, `href="/reminders"`, `href="/automations" class="notes-tab" aria-current="page"`} {
		_, tabs, found = strings.Cut(tabs, tab)
		require.True(t, found, "missing or out-of-order tab %s", tab)
	}
	lookupURL := "/automations/workflows/tasks?date=2026-12-02"
	require.Equal(t, http.StatusSeeOther, request(http.MethodGet, lookupURL, nil, "", false).Code)
	tasks := request(http.MethodGet, lookupURL, nil, "", true)
	require.Equal(t, http.StatusOK, tasks.Code)
	require.JSONEq(t, `{"date":"02-Dec-2026","tasks":[{"index":3,"text":"Купить продукты"}]}`, tasks.Body.String())
	editor := request(http.MethodGet, "/automations/workflows/new", nil, "", true)
	require.Equal(t, http.StatusOK, editor.Code)
	require.Contains(t, editor.Body.String(), "Магазин")

	draft := `{"name":"Проверка <магазина>","enabled":true,"trigger":{"taskStatus":{"date":"02-Dec-2026","targetStatus":2}},"steps":[{"id":"` + uuid.NewString() + `","waitSeconds":600}]}`
	form := url.Values{"workflow": {draft}, "request_id": {uuid.NewString()}, "task_index": {"3"}, "task_text": {task.Text}}
	saveURL := "/automations/workflows"
	require.Equal(t, http.StatusForbidden, request(http.MethodPost, saveURL, form, "https://elsewhere.test", true).Code)
	require.Nil(t, client.save)
	client.saveErr = status.Error(codes.InvalidArgument, "task condition references a step that is not always executed earlier")
	rejected := request(http.MethodPost, saveURL, form, "", true)
	require.Equal(t, http.StatusBadRequest, rejected.Code)
	require.Contains(t, rejected.Body.String(), views.WorkflowDependencyError)
	require.Contains(t, rejected.Body.String(), "Проверка &lt;магазина&gt;")
	require.EqualValues(t, 101, client.save.GetUserId())
	require.Equal(t, task.ID, client.save.GetWorkflow().GetTrigger().GetTaskStatus().GetTaskId())
	require.EqualValues(t, 600, client.save.GetWorkflow().GetSteps()[0].GetWaitSeconds())
	client.saveErr = nil
	require.Equal(t, http.StatusSeeOther, request(http.MethodPost, saveURL, form, "", true).Code)

	toggle := url.Values{"revision": {"2"}, "enabled": {"false"}}
	require.Equal(t, http.StatusSeeOther, request(http.MethodPost, "/automations/workflows/7/toggle", toggle, "", true).Code)
	require.False(t, client.save.GetWorkflow().GetEnabled())
	deleted := request(http.MethodPost, "/automations/workflows/7/delete", url.Values{"revision": {"2"}}, "", true)
	require.Equal(t, http.StatusSeeOther, deleted.Code)
	require.EqualValues(t, 101, client.deleted.GetUserId())
	require.EqualValues(t, 7, client.deleted.GetId())
}
