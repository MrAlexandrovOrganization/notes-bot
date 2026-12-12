package georeminders

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var ErrInvalidPushDevice = errors.New("invalid push device registration")

type pushDevice struct {
	environment string
	token       string
	registered  time.Time
}

// RegisterPushDevice binds a device to an authenticated mobile session. A
// token reused after signing in again belongs to the newest registration.
func (s *Store) RegisterPushDevice(ctx context.Context, user int64, sessionID, token, environment string, expiresAt time.Time) error {
	if user <= 0 || sessionID == "" || len(sessionID) > 128 || !expiresAt.After(time.Now()) ||
		len(token) == 0 || len(token) > 512 || token != strings.ToLower(token) ||
		(environment != "development" && environment != "production") {
		return ErrInvalidPushDevice
	}
	if _, err := hex.DecodeString(token); err != nil {
		return ErrInvalidPushDevice
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, query("push_registration_lock")); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, query("push_prune_revocations")); err != nil {
		return err
	}
	var revoked bool
	if err := tx.QueryRow(ctx, query("push_registration_revoked"), user, sessionID).Scan(&revoked); err != nil {
		return err
	}
	if revoked {
		return ErrInvalidPushDevice
	}
	if _, err := tx.Exec(ctx, query("push_prune_registrations"), user, sessionID, environment, token); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, query("push_register"), user, sessionID, environment, token, expiresAt); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) DeletePushDevice(ctx context.Context, user int64, sessionID string) error {
	return s.deletePushDevice(ctx, user, sessionID, time.Time{})
}

// RevokePushDevice prevents a concurrent or delayed registration from
// restoring a logged-out session until its original bearer expiry.
func (s *Store) RevokePushDevice(ctx context.Context, user int64, sessionID string, expiresAt time.Time) error {
	return s.deletePushDevice(ctx, user, sessionID, expiresAt)
}

func (s *Store) deletePushDevice(ctx context.Context, user int64, sessionID string, revokedUntil time.Time) error {
	if user <= 0 || sessionID == "" || len(sessionID) > 128 {
		return ErrInvalidPushDevice
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, query("push_registration_lock")); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, query("push_delete"), user, sessionID); err != nil {
		return err
	}
	if revokedUntil.After(time.Now()) {
		if _, err := tx.Exec(ctx, query("push_prune_revocations")); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, query("push_revoke"), user, sessionID, revokedUntil); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// SendPush attempts every active device even if one of them fails. A retry
// visits only devices without a completed receipt. APNs can accept a request
// just before a worker stops, so repeat requests share the same collapse ID.
func (s *Store) SendPush(ctx context.Context, sender *APNS, eventID, user int64, title, body string, expiresAt time.Time) error {
	if !time.Now().Before(expiresAt) {
		return nil
	}
	rows, err := s.Pool.Query(ctx, query("push_list"), user)
	if err != nil {
		return err
	}
	devices, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (pushDevice, error) {
		var d pushDevice
		err := row.Scan(&d.environment, &d.token, &d.registered)
		return d, err
	})
	if err != nil {
		return err
	}
	var deliveryError error
	for _, device := range devices {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !time.Now().Before(expiresAt) {
			break
		}
		deliveryError = errors.Join(deliveryError, s.sendToPushDevice(ctx, sender, device, eventID, user, title, body, expiresAt))
	}
	return deliveryError
}

func (s *Store) sendToPushDevice(ctx context.Context, sender *APNS, device pushDevice, eventID, user int64, title, body string, expiresAt time.Time) error {
	hash := sha256.Sum256([]byte(device.token))
	attempt := uuid.New()
	result, err := s.Pool.Exec(ctx, query("push_claim"), eventID, device.environment, hash[:], attempt, user, device.token)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		var inFlight bool
		err := s.Pool.QueryRow(ctx, query("push_is_inflight"), eventID, device.environment, hash[:], user, device.token).Scan(&inFlight)
		if inFlight {
			return errors.New("push delivery already in progress")
		}
		return err
	}
	attemptCtx, cancel := context.WithDeadline(ctx, expiresAt)
	defer cancel()
	outcome, err := sender.send(attemptCtx, device, eventID, title, body, expiresAt)
	if err != nil {
		_, releaseErr := s.Pool.Exec(ctx, query("push_release"), eventID, device.environment, hash[:], attempt)
		return errors.Join(err, releaseErr)
	}
	if outcome.inactive {
		// A 410 only invalidates registrations at or before Apple's timestamp.
		// In all other cases protect concurrent re-registration of the token.
		lastInvalid := device.registered
		if !outcome.inactiveAt.IsZero() && outcome.inactiveAt.Before(lastInvalid) {
			lastInvalid = outcome.inactiveAt
		}
		if _, err := s.Pool.Exec(ctx, query("push_deactivate"), user, device.environment, device.token, lastInvalid); err != nil {
			return err
		}
	}
	_, err = s.Pool.Exec(ctx, query("push_complete"), eventID, device.environment, hash[:], attempt)
	return err
}
