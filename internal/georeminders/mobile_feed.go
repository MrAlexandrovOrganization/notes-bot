package georeminders

import (
	"context"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	pb "notes-bot/proto/georeminders/v1"
	loc "notes-bot/proto/location/v1"
)

func (s *Server) ListMobileRules(ctx context.Context, req *pb.ListMobileRulesRequest) (*pb.ListMobileRulesResponse, error) {
	if err := s.authorize(req.GetUserId()); err != nil {
		return nil, err
	}
	rules, err := s.Store.Rules(ctx, req.GetUserId())
	if err != nil {
		return nil, safeError(err)
	}
	out := &pb.ListMobileRulesResponse{}
	if len(rules) == 0 {
		return out, nil
	}
	places, err := s.ListPlaces(ctx, &pb.ListPlacesRequest{UserId: req.GetUserId()})
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*loc.Place, len(places.GetPlaces()))
	for _, place := range places.GetPlaces() {
		byID[place.GetId()] = place
	}
	for _, rule := range rules {
		place := byID[rule.GetPlaceId()]
		if !rule.GetArmed() || place == nil {
			continue
		}
		out.Rules = append(out.Rules, &pb.MobileRule{
			Id: rule.Id, Title: rule.Title, PlaceName: place.Name, Latitude: place.Latitude,
			Longitude: place.Longitude, RadiusM: place.RadiusM, Transition: rule.Transition, Repeat: rule.Repeat,
		})
	}
	return out, nil
}

func (s *Server) ListMobileEvents(ctx context.Context, req *pb.ListMobileEventsRequest) (*pb.ListMobileEventsResponse, error) {
	if err := s.authorize(req.GetUserId()); err != nil {
		return nil, err
	}
	events, err := s.Store.mobileEvents(ctx, req.GetUserId())
	if err != nil {
		return nil, safeError(err)
	}
	return &pb.ListMobileEventsResponse{Events: events}, nil
}

func (s *Store) observeMobileEvent(ctx context.Context, event notificationEvent) error {
	_, err := s.Pool.Exec(ctx, query("mobile_feed_observe"), event.ID, event.UserID, event.ExpiresAt)
	return err
}

func (s *Store) mobileEvents(ctx context.Context, user int64) ([]*pb.MobileEvent, error) {
	rows, err := s.Pool.Query(ctx, query("mobile_feed_list"), user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []*pb.MobileEvent
	for rows.Next() {
		var event pb.MobileEvent
		var firedAt, expiresAt time.Time
		err := rows.Scan(&event.Id, &event.Title, &event.PlaceName, &event.Transition, &firedAt, &expiresAt)
		if err != nil {
			return nil, err
		}
		event.FiredAt = timestamppb.New(firedAt)
		event.ExpiresAt = timestamppb.New(expiresAt)
		events = append(events, &event)
	}
	return events, rows.Err()
}
