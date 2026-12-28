package georeminders

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/segmentio/kafka-go"
	"go.uber.org/zap"
)

const notificationTopic = "notes_geo_notifications_v1"

type notificationEvent struct {
	ID         int64     `json:"id"`
	UserID     int64     `json:"user_id"`
	Title      string    `json:"title"`
	PlaceName  string    `json:"place_name"`
	Transition string    `json:"transition"`
	ExpiresAt  time.Time `json:"expires_at"`
	FeedOnly   bool      `json:"feed_only,omitempty"`
}

// PublishNotifications relays the same rows that were committed with the rule
// and Location cursor. A crash between publishing and acknowledging can replay
// the same ID. Each channel uses that ID to deduplicate independently.
// Feed-only events must remain private to the mobile feed even if a Telegram
// or APNs consumer starts later and reads the topic from its first offset.
func (s *Store) PublishNotifications(ctx context.Context, brokers string, user int64, feedOnly bool, log *zap.Logger) {
	runNotificationPublisher(ctx, brokers, log, func(ctx context.Context, writer *kafka.Writer) (bool, error) {
		return s.publishNotification(ctx, writer, user, feedOnly)
	})
}

// PublishMobileFeed makes events observable in the native API while the old
// Telegram worker still owns the delivery lease. This lease cannot acknowledge
// a Telegram send or compete with Telegram for retries.
func (s *Store) PublishMobileFeed(ctx context.Context, brokers string, user int64, log *zap.Logger) {
	runNotificationPublisher(ctx, brokers, log, func(ctx context.Context, writer *kafka.Writer) (bool, error) {
		return s.publishFeedRecord(ctx, writer, user)
	})
}

func runNotificationPublisher(ctx context.Context, brokers string, log *zap.Logger, publish func(context.Context, *kafka.Writer) (bool, error)) {
	writer := &kafka.Writer{
		Addr: kafka.TCP(brokers), Topic: notificationTopic, RequiredAcks: kafka.RequireAll,
		AllowAutoTopicCreation: true, BatchSize: 1, MaxAttempts: 1, WriteTimeout: 8 * time.Second,
	}
	defer writer.Close()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		for range 20 {
			if ctx.Err() != nil {
				return
			}
			call, cancel := context.WithTimeout(ctx, 10*time.Second)
			found, err := publish(call, writer)
			cancel()
			if err != nil {
				if ctx.Err() == nil {
					log.Warn("geofence Kafka publish did not complete; delivery will be retried")
				}
				break
			}
			if !found {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Store) publishNotification(ctx context.Context, writer *kafka.Writer, user int64, feedOnly bool) (bool, error) {
	delivery, err := s.Claim(ctx, user)
	if err != nil || delivery == nil {
		return false, err
	}
	event := notificationEvent{
		ID: delivery.Id, UserID: user, Title: delivery.Title, FeedOnly: feedOnly, PlaceName: delivery.PlaceName,
		Transition: delivery.Transition, ExpiresAt: delivery.ExpiresAt.AsTime(),
	}
	err = writeNotification(ctx, writer, event)
	if err != nil {
		// Release promptly on publish failure if the operation still has time.
		// The lease provides recovery even if this acknowledgement fails.
		_ = s.Complete(ctx, user, event.ID, delivery.LeaseToken, false)
		return true, err
	}
	return true, s.Complete(ctx, user, event.ID, delivery.LeaseToken, true)
}

func (s *Store) publishFeedRecord(ctx context.Context, writer *kafka.Writer, user int64) (bool, error) {
	token := uuid.NewString()
	event := notificationEvent{UserID: user, FeedOnly: true}
	err := s.Pool.QueryRow(ctx, query("feed_publish_claim"), user, token).
		Scan(&event.ID, &event.Title, &event.PlaceName, &event.Transition, &event.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	err = writeNotification(ctx, writer, event)
	_, ackErr := s.Pool.Exec(ctx, query("feed_publish_complete"), event.ID, token, err == nil)
	return true, errors.Join(err, ackErr)
}

func writeNotification(ctx context.Context, writer *kafka.Writer, event notificationEvent) error {
	payload, err := json.Marshal(event)
	if err != nil {
		return err
	}
	return writer.WriteMessages(ctx, kafka.Message{Key: strconv.AppendInt(nil, event.ID, 10), Value: payload})
}

func (s *Store) ConsumeMobileFeed(ctx context.Context, brokers string, owner int64, log *zap.Logger) {
	consumeNotifications(ctx, brokers, "notes-geo-mobile", owner, log, s.observeMobileEvent)
}

func (s *Store) ConsumeTelegram(ctx context.Context, brokers string, owner int64, log *zap.Logger) {
	consumeNotifications(ctx, brokers, "notes-geo-telegram", owner, log, func(ctx context.Context, event notificationEvent) error {
		if event.FeedOnly {
			return nil
		}
		_, err := s.Pool.Exec(ctx, query("telegram_enqueue"), event.ID, event.UserID)
		return err
	})
}

func (s *Store) ConsumeAPNS(ctx context.Context, brokers string, owner int64, sender *APNS, log *zap.Logger) {
	consumeNotifications(ctx, brokers, "notes-geo-apns", owner, log, func(ctx context.Context, event notificationEvent) error {
		if event.FeedOnly {
			return nil
		}
		var active bool
		err := s.Pool.QueryRow(ctx, query("notification_active"), event.ID, event.UserID).Scan(&active)
		if err != nil || !active {
			return err
		}
		prefix := "Вы вышли из места «"
		if event.Transition == "entered" {
			prefix = "Вы пришли в место «"
		}
		return s.SendPush(ctx, sender, event.ID, event.UserID, event.Title, prefix+event.PlaceName+"»", event.ExpiresAt)
	})
}

func consumeNotifications(ctx context.Context, brokers, group string, owner int64, log *zap.Logger, deliver func(context.Context, notificationEvent) error) {
	for ctx.Err() == nil {
		reader := kafka.NewReader(kafka.ReaderConfig{
			Brokers: []string{brokers}, Topic: notificationTopic, GroupID: group,
			StartOffset: kafka.FirstOffset, MaxWait: time.Second,
		})
		consumeNotificationRecords(ctx, reader, owner, log.With(zap.String("group", group)), deliver)
		reader.Close()
		if ctx.Err() == nil {
			log.Warn("geofence Kafka consumer reconnecting", zap.String("group", group))
			waitForNotificationRetry(ctx)
		}
	}
}

func consumeNotificationRecords(ctx context.Context, reader *kafka.Reader, owner int64, log *zap.Logger, deliver func(context.Context, notificationEvent) error) {
	for ctx.Err() == nil {
		message, err := reader.FetchMessage(ctx)
		if err != nil {
			return
		}
		var event notificationEvent
		if err := json.Unmarshal(message.Value, &event); err != nil || !event.valid(owner) {
			log.Warn("invalid geofence notification skipped", zap.Int("partition", message.Partition), zap.Int64("offset", message.Offset))
		} else {
			for ctx.Err() == nil && time.Now().Before(event.ExpiresAt) {
				call, cancel := context.WithDeadline(ctx, event.ExpiresAt)
				err := deliver(call, event)
				cancel()
				if err == nil {
					break
				}
				if ctx.Err() == nil {
					log.Warn("geofence channel delivery failed; retrying", zap.Int64("delivery_id", event.ID))
				}
				waitForNotificationRetry(ctx)
			}
		}
		if ctx.Err() != nil {
			return
		}
		commitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = reader.CommitMessages(commitCtx, message)
		cancel()
		if err != nil {
			return
		}
	}
}

func (event notificationEvent) valid(owner int64) bool {
	return event.ID > 0 && event.UserID == owner && event.Title != "" &&
		(event.Transition == "entered" || event.Transition == "exited") &&
		!event.ExpiresAt.IsZero() && event.ExpiresAt.Before(time.Now().Add(time.Hour+time.Minute))
}

func waitForNotificationRetry(ctx context.Context) {
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}
