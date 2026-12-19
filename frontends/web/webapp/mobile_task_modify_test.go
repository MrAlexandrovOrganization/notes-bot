package webapp

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "notes-bot/proto/notes"
)

type modifyMobileCore struct {
	*fakeCore
	request *pb.ModifyTaskRequest
}

func (c *modifyMobileCore) ModifyTask(_ context.Context, req *pb.ModifyTaskRequest) (bool, error) {
	c.request = req
	if req.Selection.ExpectedContentHash != "hash" {
		return false, status.Error(codes.FailedPrecondition, "private")
	}
	return true, nil
}

func TestMobileModifyTask(t *testing.T) {
	app := testApp(t)
	core := &modifyMobileCore{fakeCore: newFakeCore()}
	app.Core = core
	token := app.signSession("android-"+newSessionID(), time.Now().Add(time.Hour))
	h := app.NewMobileRouter()
	const prefix = `{"date":"08-Dec-2026","index":2,"text":"Задача","id":"identity","content_hash":"hash",`
	for _, tc := range []struct{ action, change string }{{"edit", `"new_text":"Новая"}`}, {"move", `"destination":0}`}} {
		url := "/mobile/v1/task/" + tc.action
		body := prefix + tc.change
		require.Equal(t, 401, mobileRequest(h, "POST", url, "", body).Code)
		result := mobileRequest(h, "POST", url, token, body)
		require.Equal(t, 200, result.Code)
		require.JSONEq(t, `{"stored":true}`, result.Body.String())
		req := core.request
		require.Equal(t, "08-Dec-2026", req.Selection.Date)
		require.Equal(t, int32(2), req.Selection.TaskIndex)
		require.Equal(t, "Задача", req.Selection.ExpectedText)
		require.Equal(t, "identity", req.Selection.TaskId)
		if tc.action == "edit" {
			require.Equal(t, "Новая", req.GetNewText())
		} else {
			require.IsType(t, &pb.ModifyTaskRequest_Destination{}, req.Change)
			require.Zero(t, req.GetDestination())
		}
		result = mobileRequest(h, "POST", url, token, strings.Replace(body, `"hash"`, `"old"`, 1))
		require.Equal(t, 409, result.Code)
		require.NotContains(t, result.Body.String(), "private")
		for _, bad := range []string{strings.Replace(body, `"index":2,`, "", 1), prefix + `"new_text":"a","destination":1}`, prefix + `"destination":-1}`, prefix + `"new_text":" "}`} {
			require.Equal(t, 400, mobileRequest(h, "POST", url, token, bad).Code)
		}
	}
}
