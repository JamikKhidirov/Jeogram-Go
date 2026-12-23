package service

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	authrepo "github.com/jeogram/messenger/internal/modules/auth/repository"
	chatrepo "github.com/jeogram/messenger/internal/modules/chat/repository"
	"github.com/jeogram/messenger/internal/modules/notification/domain"
	devrepo "github.com/jeogram/messenger/internal/modules/notification/repository"
	"github.com/jeogram/messenger/internal/pkg/events"
	"github.com/jeogram/messenger/internal/pkg/realtime"
	"github.com/jeogram/messenger/internal/pkg/ws"
	"github.com/rs/zerolog/log"
)

// NotificationService consumes message events and fans them out to push + realtime.
type NotificationService struct {
	devices     *devrepo.DeviceRepository
	notifs      *devrepo.NotificationRepository
	users       *authrepo.UserRepository
	chats       *chatrepo.ChatRepository
	push        *PushService
	hub         realtime.Broadcaster
	producer    *events.Producer
	notifyTopic string
}

func NewNotificationService(
	devices *devrepo.DeviceRepository,
	notifs *devrepo.NotificationRepository,
	users *authrepo.UserRepository,
	chats *chatrepo.ChatRepository,
	push *PushService,
	hub realtime.Broadcaster,
	producer *events.Producer,
	notifyTopic string,
) *NotificationService {
	return &NotificationService{
		devices:     devices,
		notifs:      notifs,
		users:       users,
		chats:       chats,
		push:        push,
		hub:         hub,
		producer:    producer,
		notifyTopic: notifyTopic,
	}
}

// HandleMessageCreated delivers a realtime + push notification to every
// participant of the chat except the sender.
func (s *NotificationService) HandleMessageCreated(ctx context.Context, ev events.MessageCreatedEvent) {
	participants, err := s.chats.Participants(ctx, ev.ChatID)
	if err != nil {
		log.Error().Err(err).Str("chat", ev.ChatID).Msg("cannot load participants")
		return
	}
	sender, err := s.users.GetByID(ctx, ev.SenderID)
	if err != nil {
		log.Error().Err(err).Msg("cannot load sender")
		return
	}

	for _, uid := range participants {
		if uid == ev.SenderID {
			continue
		}
		body := previewFor(ev)
		title := sender.DisplayName

		// Persist in-app notification.
		n := &domain.Notification{
			ID:        uuid.NewString(),
			UserID:    uid,
			ChatID:    ev.ChatID,
			MessageID: ev.MessageID,
			Title:     title,
			Body:      body,
			Type:      ev.Type,
			Read:      false,
		}
		if err := s.notifs.Create(ctx, n); err != nil {
			log.Error().Err(err).Msg("could not store notification")
		}

		// In-app уведомление — отдельное realtime-событие "notification"
		// (само сообщение клиент получает в "message.new").
		if s.hub != nil {
			s.hub.SendToUsers([]string{uid}, ws.Outbound{
				Type: "notification",
				Payload: domain.PublicNotification{
					ID:        n.ID,
					ChatID:    n.ChatID,
					MessageID: n.MessageID,
					Title:     n.Title,
					Body:      n.Body,
					Type:      n.Type,
					Read:      n.Read,
					CreatedAt: n.CreatedAt.Format(time.RFC3339),
				},
			})
		}

		// Примечание: мгновенная доставка сообщения в WebSocket выполняется
		// напрямую из message-сервиса (Send), поэтому здесь хабом не шлём,
		// чтобы не дублировать доставку. Консьюмер отвечает за хранение
		// in-app уведомлений и push-рассылку.

		// Push notification to registered devices.
		devices, err := s.devices.TokensForUser(ctx, uid)
		if err != nil {
			log.Error().Err(err).Msg("cannot load devices")
			continue
		}
		s.push.Notify(ctx, devices, domain.PushPayload{
			UserID:    uid,
			Title:     title,
			Body:      body,
			ChatID:    ev.ChatID,
			MessageID: ev.MessageID,
			Type:      ev.Type,
		})

		// Forward to an external notification topic for other consumers.
		if s.producer != nil {
			if b, err := json.Marshal(n); err == nil {
				_ = s.producer.Publish(ctx, s.notifyTopic, uid, b)
			}
		}
	}
}

// RegisterDevice stores (or updates) a push token for a user.
func (s *NotificationService) RegisterDevice(ctx context.Context, userID string, platform domain.Platform, token string, meta domain.DeviceMeta) error {
	d := &domain.DeviceToken{
		UserID:      userID,
		Platform:    platform,
		Token:       token,
		DeviceModel: meta.DeviceModel,
		OSVersion:   meta.OSVersion,
		AppVersion:  meta.AppVersion,
		Locale:      meta.Locale,
		Timezone:    meta.Timezone,
		LastIP:      meta.IP,
		UserAgent:   meta.UserAgent,
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
	}
	if err := s.devices.Upsert(ctx, d); err != nil {
		log.Error().Err(err).Msg("could not register device")
		return err
	}
	return nil
}

// List returns a user's in-app notifications.
func (s *NotificationService) List(ctx context.Context, userID string) ([]domain.PublicNotification, error) {
	ns, err := s.notifs.List(ctx, userID, 50, 0)
	if err != nil {
		return nil, err
	}
	out := make([]domain.PublicNotification, 0, len(ns))
	for i := range ns {
		out = append(out, domain.PublicNotification{
			ID:        ns[i].ID,
			ChatID:    ns[i].ChatID,
			MessageID: ns[i].MessageID,
			Title:     ns[i].Title,
			Body:      ns[i].Body,
			Type:      ns[i].Type,
			Read:      ns[i].Read,
			CreatedAt: ns[i].CreatedAt.Format(time.RFC3339),
		})
	}
	return out, nil
}

// MarkAllRead marks every notification for a user as read.
func (s *NotificationService) MarkAllRead(ctx context.Context, userID string) error {
	return s.notifs.MarkAllRead(ctx, userID)
}

// MarkRead помечает прочитанными конкретные уведомления.
// Пустой список id означает «отметить все».
func (s *NotificationService) MarkRead(ctx context.Context, userID string, ids []string) error {
	if len(ids) == 0 {
		return s.notifs.MarkAllRead(ctx, userID)
	}
	return s.notifs.MarkRead(ctx, userID, ids)
}

// UnreadCount returns the number of unread notifications for a user.
func (s *NotificationService) UnreadCount(ctx context.Context, userID string) (int64, error) {
	return s.notifs.UnreadCount(ctx, userID)
}

// DeleteOne удаляет одно уведомление пользователя.
func (s *NotificationService) DeleteOne(ctx context.Context, id, userID string) error {
	return s.notifs.Delete(ctx, id, userID)
}

// DeleteAll удаляет все уведомления пользователя.
func (s *NotificationService) DeleteAll(ctx context.Context, userID string) error {
	return s.notifs.DeleteAll(ctx, userID)
}

// Run consumes the message.created topic until the context is cancelled.
func (s *NotificationService) Run(ctx context.Context, consumer *events.Consumer) {
	log.Info().Msg("notification consumer started")
	for {
		msg, err := consumer.Read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Error().Err(err).Msg("kafka read error")
			continue
		}
		var ev events.MessageCreatedEvent
		if err := json.Unmarshal(msg.Value, &ev); err != nil {
			log.Error().Err(err).Msg("could not unmarshal event")
			continue
		}
		s.HandleMessageCreated(ctx, ev)
	}
}

func previewFor(ev events.MessageCreatedEvent) string {
	switch ev.Type {
	case "text":
		return ev.Text
	case "voice":
		return "🎤 Voice message"
	case "image":
		return "📷 Photo"
	default:
		return "New message"
	}
}
