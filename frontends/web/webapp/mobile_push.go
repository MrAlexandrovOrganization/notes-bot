package webapp

import (
	"context"
	"net/http"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"
	pb "notes-bot/proto/georeminders/v1"
)

type mobileSessionKey struct{}

func (a *App) mobileRegisterPushDevice(w http.ResponseWriter, r *http.Request) {
	if a.GeoReminders == nil {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	var request struct {
		Token       string `json:"token"`
		Environment string `json:"environment"`
	}
	if !mobileDecode(w, r, &request) {
		return
	}
	session := r.Context().Value(mobileSessionKey{}).(sessionToken)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	_, err := a.GeoReminders.RegisterPushDevice(ctx, &pb.RegisterPushDeviceRequest{
		UserId: a.Cfg.RootID, SessionId: session.ID, Token: request.Token,
		Environment: request.Environment, ExpiresAt: timestamppb.New(session.Expiry),
	})
	if err != nil {
		mobileFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) mobileDeletePushDevice(w http.ResponseWriter, r *http.Request) {
	if a.GeoReminders == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	session := r.Context().Value(mobileSessionKey{}).(sessionToken)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	_, err := a.GeoReminders.DeletePushDevice(ctx, &pb.DeletePushDeviceRequest{
		UserId: a.Cfg.RootID, SessionId: session.ID,
	})
	if err != nil {
		mobileFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) revokeMobilePush(ctx context.Context) error {
	session := ctx.Value(mobileSessionKey{}).(sessionToken)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := a.GeoReminders.DeletePushDevice(ctx, &pb.DeletePushDeviceRequest{
		UserId: a.Cfg.RootID, SessionId: session.ID, RevokedUntil: timestamppb.New(session.Expiry),
	})
	return err
}
