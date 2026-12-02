package webapp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"notes-bot/frontends/telegram/resources"
	pb "notes-bot/proto/notes"
)

type noteEditingCore struct {
	*fakeCore
	content, revision string
	last              *pb.NoteEditTarget
}

func (c *noteEditingCore) ReadNoteEdit(_ context.Context, target *pb.NoteEditTarget) (*pb.ReadMarkdownResponse, error) {
	c.last = target
	return &pb.ReadMarkdownResponse{Content: c.content, Revision: c.revision}, nil
}

func (c *noteEditingCore) SaveNoteEdit(ctx context.Context, req *pb.SaveNoteEditRequest) (*pb.ReadMarkdownResponse, error) {
	if req.ExpectedRevision != c.revision {
		return nil, status.Error(codes.Aborted, "private note contents")
	}
	c.content, c.revision = req.Content, c.revision+"-updated"
	return c.ReadNoteEdit(ctx, req.Note)
}

func TestWebNoteEditKeepsDraftAndShowsCurrentVersion(t *testing.T) {
	a := testApp(t)
	core := &noteEditingCore{fakeCore: newFakeCore(), content: "Initial", revision: "first"}
	a.Core = core
	handler := a.NewRouter()
	cookie := a.signSession(newSessionID(), time.Now().Add(time.Hour))
	request := func(method, location string, form url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, location, strings.NewReader(form.Encode()))
		r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: cookie})
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	day := request(http.MethodGet, "/day", nil)
	require.Equal(t, 200, day.Code)
	require.Contains(t, day.Body.String(), "/note/edit?date=01-Jan-2026")
	file := request(http.MethodGet, "/browse/file?path=Nested%2FExample.md", nil)
	require.Equal(t, 200, file.Code)
	require.Contains(t, file.Body.String(), "/note/edit?path=Nested%2FExample.md")
	editorURL := "/note/edit?date=01-Jan-2026"
	editor := request(http.MethodGet, editorURL, nil)
	require.Equal(t, 200, editor.Code)
	require.Contains(t, editor.Body.String(), "Initial")
	require.Contains(t, editor.Body.String(), resources.NoteEditDiaryHint)

	core.content, core.revision = "Server </textarea> edit", "concurrent"
	form := url.Values{"content": {"Draft <script>\r\nLine"}, "revision": {"first"}}
	conflict := request(http.MethodPost, editorURL, form)
	require.Equal(t, 409, conflict.Code)
	require.Contains(t, conflict.Body.String(), "Draft &lt;script&gt;")
	require.Contains(t, conflict.Body.String(), "Server &lt;/textarea&gt; edit")
	require.Contains(t, conflict.Body.String(), resources.NoteEditSaveAfterReview)
	require.NotContains(t, conflict.Body.String(), "private note contents")
	require.Equal(t, "Server </textarea> edit", core.content)
	form.Set("revision", "concurrent")
	saved := request(http.MethodPost, editorURL, form)
	require.Equal(t, 303, saved.Code)
	require.Equal(t, "/day?date=01-Jan-2026", saved.Header().Get("Location"))
	require.Equal(t, "Draft <script>\nLine", core.content)
}

func TestMobileNoteEditorUsesProtectedVersionedRoute(t *testing.T) {
	a := testApp(t)
	core := &noteEditingCore{fakeCore: newFakeCore(), content: "Initial", revision: "first"}
	a.Core = core
	handler := a.NewMobileRouter()
	token := a.signSession("android-"+newSessionID(), time.Now().Add(time.Hour))
	editorURL := "/mobile/v1/note/edit?path=" + url.QueryEscape("Папка/Заметка.md")
	require.Equal(t, 401, mobileRequest(handler, "GET", editorURL, "", "").Code)
	got := mobileRequest(handler, "GET", editorURL, token, "")
	require.Equal(t, 200, got.Code)
	require.Equal(t, "Папка/Заметка.md", core.last.GetRelpath())
	require.JSONEq(t, `{"content":"Initial","revision":"first"}`, got.Body.String())
	require.Equal(t, 400, mobileRequest(handler, "GET", editorURL+"&date=01-Jan-2026", token, "").Code)
	require.Equal(t, 400, mobileRequest(handler, "PUT", editorURL, token, `{"revision":"first"}`).Code)
	conflict := mobileRequest(handler, "PUT", editorURL, token, `{"content":"Draft","revision":"stale"}`)
	require.Equal(t, 409, conflict.Code)
	require.JSONEq(t, `{"error":409}`, conflict.Body.String())
	require.Equal(t, "Initial", core.content)
	largeText := strings.Repeat("а", 150000)
	input, err := json.Marshal(map[string]string{"content": largeText, "revision": "first"})
	require.NoError(t, err)
	saved := mobileRequest(handler, "PUT", editorURL, token, string(input))
	require.Equal(t, 200, saved.Code)
	require.Equal(t, largeText, core.content)
}
