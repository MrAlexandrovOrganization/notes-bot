package automations

import (
	"context"
	"errors"
	"strconv"
	"time"

	loc "notes-bot/proto/location/v1"
)

const workflowLocationMaxAge = 5 * time.Minute

func (s *WorkflowServer) PollLocation(ctx context.Context) error {
	if s.Location == nil || s.Owner <= 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var cursor int64
	if err := s.Store.Pool.QueryRow(ctx, query("workflow_location_cursor"), s.Owner).Scan(&cursor); err != nil {
		return err
	}
	outgoing := s.outgoingLocation(ctx)
	feed, err := s.Location.ListEvents(outgoing, &loc.ListEventsRequest{AfterSequence: cursor, Limit: 100})
	if err != nil {
		return err
	}
	if err = validateWorkflowLocationFeed(feed, cursor); err != nil {
		return err
	}
	if len(feed.GetEvents()) == 0 {
		return nil
	}
	places, err := s.Location.ListPlaces(outgoing, &loc.ListPlacesRequest{})
	if err != nil {
		return err
	}
	return s.Store.applyWorkflowLocation(ctx, s.Owner, cursor, feed, places.GetPlaces(), time.Now().UTC())
}

func validateWorkflowLocationFeed(feed *loc.ListEventsResponse, after int64) error {
	last := after
	for _, event := range feed.GetEvents() {
		if event.GetSequence() <= last {
			return errors.New("unordered place event feed")
		}
		last = event.GetSequence()
	}
	if feed == nil || feed.GetNextSequence() != last {
		return errors.New("invalid place event cursor")
	}
	return nil
}

func (s *Store) applyWorkflowLocation(ctx context.Context, user, cursor int64, feed *loc.ListEventsResponse, places []*loc.Place, now time.Time) error {
	versions := make(map[string]int64, len(places))
	for _, place := range places {
		versions[place.GetId()] = place.GetVersion()
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, query("workflow_location_init"), user); err != nil {
		return err
	}
	var actual int64
	if err = tx.QueryRow(ctx, query("workflow_location_lock"), user).Scan(&actual); err != nil {
		return err
	}
	if actual != cursor {
		return nil
	}
	for _, event := range feed.GetEvents() {
		transition, ok := matchWorkflowLocation(event, versions, now)
		if !ok {
			continue
		}
		trigger := workflowMatch{workflowPlace, event.GetPlaceId(), transition}
		key := "places:" + strconv.FormatInt(event.GetSequence(), 10)
		if err = enqueueWorkflowEvent(ctx, tx, user, trigger, key, event.GetOccurredAt().AsTime(), event.GetConfirmedAt().AsTime()); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, query("workflow_location_advance"), user, feed.GetNextSequence()); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func matchWorkflowLocation(e *loc.PlaceEvent, versions map[string]int64, now time.Time) (string, bool) {
	if e.GetPlaceVersion() <= 0 || versions[e.GetPlaceId()] != e.GetPlaceVersion() ||
		e.GetOccurredAt().CheckValid() != nil || e.GetConfirmedAt().CheckValid() != nil {
		return "", false
	}
	confirmed := e.GetConfirmedAt().AsTime()
	if e.GetOccurredAt().AsTime().After(confirmed) || confirmed.After(now.Add(30*time.Second)) || now.Sub(confirmed) > workflowLocationMaxAge {
		return "", false
	}
	switch e.GetTransition() {
	case "entered":
		return "enter", true
	case "exited":
		return "exit", true
	default:
		return "", false
	}
}
