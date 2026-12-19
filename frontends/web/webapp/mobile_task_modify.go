package webapp

import (
	"net/http"
	"strings"

	"notes-bot/frontends/telegram/clients"
	"notes-bot/internal/taskidentity"
	pb "notes-bot/proto/notes"
)

func (a *App) mobileModifyTask(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Date        string  `json:"date"`
		Index       *int32  `json:"index"`
		Text        string  `json:"text"`
		ID          string  `json:"id"`
		Hash        string  `json:"content_hash"`
		NewText     *string `json:"new_text"`
		Destination *int32  `json:"destination"`
	}
	if !mobileDecode(w, r, &body) {
		return
	}
	if body.Date == "" || body.Index == nil || *body.Index < 0 || strings.TrimSpace(body.Text) == "" || body.Hash == "" {
		mobileError(w, http.StatusBadRequest)
		return
	}
	req := &pb.ModifyTaskRequest{Selection: &pb.DeleteTaskRequest{
		Date: body.Date, TaskIndex: *body.Index, ExpectedText: body.Text, TaskId: body.ID, ExpectedContentHash: body.Hash,
	}}
	switch {
	case r.URL.Path == "/mobile/v1/task/edit" && body.Destination == nil && body.NewText != nil && taskidentity.ValidTitle(*body.NewText):
		req.Change = &pb.ModifyTaskRequest_NewText{NewText: *body.NewText}
	case r.URL.Path == "/mobile/v1/task/move" && body.NewText == nil && body.Destination != nil && *body.Destination >= 0:
		req.Change = &pb.ModifyTaskRequest_Destination{Destination: *body.Destination}
	default:
		mobileError(w, http.StatusBadRequest)
		return
	}
	service, ok := a.Core.(clients.ModifyTaskService)
	if !ok {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	stored, err := service.ModifyTask(r.Context(), req)
	if err != nil {
		mobileFailure(w, err)
		return
	}
	if !stored {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	mobileJSON(w, http.StatusOK, map[string]bool{"stored": true})
}
