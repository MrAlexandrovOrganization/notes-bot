package webapp

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMarkdownTaskPreservesIndentAndOnlyChangesSelectedLine(t *testing.T) {
	a := testApp(t)
	core := &noteEditingCore{fakeCore: newFakeCore(), content: "- parent\n\t- [ ] same\n\t- [ ] same\n\t- [x] old  [completion:: 2020-01-02]\n", revision: "first"}
	a.Core = core
	line := base64.RawURLEncoding.EncodeToString([]byte("\t- [ ] same"))
	send := func(line string, occurrence, count int) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"note":"Folder/note.md","line":%q,"occurrence":%d,"count":%d}`, line, occurrence, count)
		req := httptest.NewRequest(http.MethodPost, "/notes/task", strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: a.signSession(newSessionID(), time.Now().Add(time.Hour))})
		res := httptest.NewRecorder()
		a.NewRouter().ServeHTTP(res, req)
		return res
	}
	require.Equal(t, http.StatusNoContent, send(line, 1, 2).Code)
	require.Contains(t, core.content, "\t- [ ] same\n\t- [x] same  [completion:: ")
	require.Equal(t, http.StatusConflict, send(line, 1, 2).Code)
	old := base64.RawURLEncoding.EncodeToString([]byte("\t- [x] old  [completion:: 2020-01-02]"))
	require.Equal(t, http.StatusNoContent, send(old, 0, 1).Code)
	require.Contains(t, core.content, "\t- [ ] old\n")
}
