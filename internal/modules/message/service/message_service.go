package service

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jeogram/messenger/internal/config"
	chatdomain "github.com/jeogram/messenger/internal/modules/chat/domain"
	chatrepo "github.com/jeogram/messenger/internal/modules/chat/repository"
	"github.com/jeogram/messenger/internal/modules/message/domain"
	msgrepo "github.com/jeogram/messenger/internal/modules/message/repository"
	"github.com/jeogram/messenger/internal/pkg/cache"
	"github.com/jeogram/messenger/internal/pkg/events"
	"github.com/jeogram/messenger/internal/pkg/linkpreview"
	"github.com/jeogram/messenger/internal/pkg/realtime"
	"github.com/jeogram/messenger/internal/pkg/webhook"
	"github.com/jeogram/messenger/internal/pkg/ws"
	"github.com/rs/zerolog/log"
)

// ErrForbidden indicates the user may not act on the message/chat.
var ErrForbidden = errors.New("forbidden")

// ErrInvalidRecordingType indicates an unsupported recording media type.
var ErrInvalidRecordingType = errors.New("recording type must be audio or video")

// MessageService implements messaging use cases and publishes domain events.
type MessageService struct {
	repo     *msgrepo.MessageRepository
	chats    *chatrepo.ChatRepository
	kafka    *events.Producer
	topics   config.KafkaConfig
	hub      realtime.Broadcaster
	msgCfg   config.MessageConfig
	redis    *cache.Redis
	webhooks *webhook.Dispatcher
	// directNotify вызывается, когда Kafka выключена: создаёт in-app
	// уведомления и отправляет push без отдельного консьюмера.
	directNotify func(context.Context, events.MessageCreatedEvent)
	lpCfg        config.LinkPreviewConfig
	lpFetcher    *linkpreview.Fetcher
	botDispatch  func(context.Context, *domain.Message)
}

// SetLinkPreview включает кэшируемые OpenGraph-превью ссылок в текстовых сообщениях.
func (s *MessageService) SetLinkPreview(cfg config.LinkPreviewConfig) {
	s.lpCfg = cfg
	if cfg.Enabled {
		s.lpFetcher = linkpreview.NewFetcher(cfg)
	} else {
		s.lpFetcher = nil
	}
}

// SetBotDispatcher подключает доставку сообщений в вебхуки ботов-участников чата.
func (s *MessageService) SetBotDispatcher(fn func(context.Context, *domain.Message)) {
	s.botDispatch = fn
}

func NewMessageService(repo *msgrepo.MessageRepository, chats *chatrepo.ChatRepository, kafka *events.Producer, topics config.KafkaConfig, hub realtime.Broadcaster, msgCfg config.MessageConfig, redis *cache.Redis, webhooks *webhook.Dispatcher) *MessageService {
	return &MessageService{repo: repo, chats: chats, kafka: kafka, topics: topics, hub: hub, msgCfg: msgCfg, redis: redis, webhooks: webhooks}
}

// SetDirectNotifier подключает прямой обработчик события "сообщение создано"
// (используется, когда Kafka выключена).
func (s *MessageService) SetDirectNotifier(fn func(context.Context, events.MessageCreatedEvent)) {
	s.directNotify = fn
}

// msgListKey returns the Redis key for a chat's message list page.
func msgListKey(chatID string, limit, offset int) string {
	return "msgs:chat:" + chatID + ":" + strconv.Itoa(limit) + ":" + strconv.Itoa(offset)
}

// invalidateMsgCache drops cached message lists for a chat.
func (s *MessageService) invalidateMsgCache(ctx context.Context, chatID string) {
	if s.redis == nil {
		return
	}
	// Удаляем все страницы кэша сообщений чата (паттерн через DEL по ключам не
	// поддерживается в базовом клиенте, поэтому инвалидируем типовые лимиты).
	for _, lim := range []int{20, 50, 100} {
		_ = s.redis.Del(ctx, msgListKey(chatID, lim, 0))
	}
}

// invalidateChatListCaches drops cached chat lists for all chat participants
// (unread counts and last-message previews change with message mutations).
func (s *MessageService) invalidateChatListCaches(ctx context.Context, chatID string) {
	if s.redis == nil {
		return
	}
	if participants, err := s.chats.Participants(ctx, chatID); err == nil && len(participants) > 0 {
		keys := make([]string, 0, len(participants)*3)
		for _, p := range participants {
			base := "chats:user:" + p
			keys = append(keys, base, base+":archived:true", base+":archived:false")
		}
		_ = s.redis.Del(ctx, keys...)
	}
}

// invalidateAfterChange invalidates both message list and chat list caches.
func (s *MessageService) invalidateAfterChange(ctx context.Context, chatID string) {
	s.invalidateMsgCache(ctx, chatID)
	s.invalidateChatListCaches(ctx, chatID)
}

// requireChatParticipant ensures the chat exists (chatrepo.ErrChatNotFound)
// and the user is one of its participants (ErrForbidden otherwise).
func (s *MessageService) chatForParticipant(ctx context.Context, chatID, userID string) (*chatdomain.Chat, error) {
	chat, err := s.chats.Get(ctx, chatID)
	if err != nil {
		return nil, err
	}
	ok, err := s.chats.IsParticipant(ctx, chatID, userID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrForbidden
	}
	return chat, nil
}

func (s *MessageService) requireChatParticipant(ctx context.Context, chatID, userID string) error {
	_, err := s.chatForParticipant(ctx, chatID, userID)
	return err
}

// Send stores a message and publishes a MessageCreated event to Kafka.
// Если указан scheduled_at в будущем, сообщение сохраняется со статусом
// "scheduled" и публикуется фоновым воркером в назначенное время.
// Для каналов отправлять сообщения могут только владелец и администраторы.
// TTL (исчезающие сообщения) задаётся в req.TTLSeconds или берётся из чата.
func (s *MessageService) Send(ctx context.Context, senderID string, req domain.SendMessageRequest) (*domain.PublicMessage, error) {
	chat, err := s.chatForParticipant(ctx, req.ChatID, senderID)
	if err != nil {
		return nil, err
	}
	if chat.Type == chatdomain.ChatTypeChannel {
		admin, err := s.chats.IsAdmin(ctx, req.ChatID, senderID)
		if err != nil {
			return nil, err
		}
		if !admin {
			return nil, ErrForbidden
		}
	}
	if req.TTLSeconds < 0 {
		return nil, errors.New("ttl_seconds must be >= 0")
	}
	msgType := domain.MessageType(req.Type)
	if msgType == domain.TypeText && req.Text == "" {
		return nil, errors.New("text is required for text messages")
	}
	if !isValidMessageType(msgType) {
		return nil, errors.New("unsupported message type")
	}
	if msgType != domain.TypeText && msgType != domain.TypePoll && req.MediaURL == "" {
		return nil, errors.New("media_url is required for media messages")
	}

	var poll *domain.Poll
	text := req.Text
	if msgType == domain.TypePoll {
		payload := req.Poll
		if payload == nil {
			return nil, errors.New("poll payload is required for poll messages")
		}
		question := strings.TrimSpace(payload.Question)
		if question == "" {
			question = strings.TrimSpace(req.Text)
		}
		if question == "" {
			return nil, errors.New("poll question is required")
		}
		opts := make([]domain.PollOption, 0, len(payload.Options))
		for _, raw := range payload.Options {
			if v := strings.TrimSpace(raw); v != "" {
				opts = append(opts, domain.PollOption{Text: v})
			}
		}
		if len(opts) < 2 || len(opts) > 10 {
			return nil, errors.New("poll must have between 2 and 10 options")
		}
		var closesAt *time.Time
		if strings.TrimSpace(payload.ClosesAt) != "" {
			if t, perr := time.Parse(time.RFC3339, payload.ClosesAt); perr == nil {
				closesAt = &t
			} else {
				return nil, errors.New("invalid poll closes_at (RFC3339 required)")
			}
		}
		text = question
		poll = &domain.Poll{
			ID:        uuid.NewString(),
			ChatID:    req.ChatID,
			CreatorID: senderID,
			Question:  question,
			Options:   opts,
			Multiple:  payload.Multiple,
			Anonymous: payload.Anonymous,
			ClosesAt:  closesAt,
		}
	}

	now := time.Now()
	msg := &domain.Message{
		ChatID:    req.ChatID,
		SenderID:  senderID,
		Type:      msgType,
		Text:      text,
		MediaURL:  req.MediaURL,
		Status:    domain.StatusSent,
		CreatedAt: now,
	}
	if req.ReplyTo != "" {
		msg.ReplyToID = &req.ReplyTo
	}
	if poll != nil {
		msg.PollID = &poll.ID
	}

	// Отложенная публикация.
	if req.ScheduledAt != "" {
		if t, perr := time.Parse(time.RFC3339, req.ScheduledAt); perr == nil && t.After(time.Now()) {
			msg.Status = domain.StatusScheduled
			msg.ScheduledAt = &t
			msg.CreatedAt = t
		}
	}

	// Исчезающие сообщения: TTL из запроса или из настроек чата.
	ttl := req.TTLSeconds
	if ttl == 0 && chat.DefaultTTLSeconds > 0 {
		ttl = chat.DefaultTTLSeconds
	}
	if ttl > 0 {
		expires := msg.CreatedAt.Add(time.Duration(ttl) * time.Second)
		msg.TTLSeconds = ttl
		msg.ExpiresAt = &expires
	}

	// Превью первой ссылки в тексте (ошибки сети не мешают отправке).
	if msg.Type == domain.TypeText && s.lpFetcher != nil && s.lpCfg.Enabled {
		if urls := linkpreview.ExtractURLs(req.Text); len(urls) > 0 {
			if preview, perr := s.resolveLinkPreview(ctx, urls[0], false); perr == nil && preview != nil {
				msg.PreviewURLHash = preview.URLHash
			}
		}
	}

	if err := s.repo.Create(ctx, msg); err != nil {
		return nil, err
	}
	if poll != nil {
		poll.MessageID = msg.ID
		if err := s.repo.CreatePoll(ctx, poll); err != nil {
			return nil, err
		}
	}
	s.invalidateAfterChange(ctx, req.ChatID)
	if err := s.chats.Touch(ctx, req.ChatID); err != nil {
		log.Warn().Err(err).Msg("could not touch chat")
	}

	// Отложенные сообщения не доставляются сразу — их опубликует воркер.
	if msg.Status == domain.StatusScheduled {
		return s.toPublic(ctx, msg)
	}

	s.deliver(ctx, msg)
	return s.toPublic(ctx, msg)
}

// deliver публикует уже сохранённое (и готовое к отправке) сообщение:
// Kafka-событие, realtime-доставка участникам и webhook-уведомление.
func (s *MessageService) deliver(ctx context.Context, msg *domain.Message) {
	event := events.MessageCreatedEvent{
		MessageID: msg.ID,
		ChatID:    msg.ChatID,
		SenderID:  msg.SenderID,
		Type:      string(msg.Type),
		Text:      msg.Text,
		MediaURL:  msg.MediaURL,
		CreatedAt: msg.CreatedAt,
	}
	if s.kafka != nil {
		if err := s.kafka.Publish(ctx, s.topics.MessageTopic, msg.ChatID, event); err != nil {
			log.Error().Err(err).Msg("failed to publish message.created event")
		}
	} else if s.directNotify != nil {
		// Kafka выключена — обрабатываем событие напрямую (in-app уведомления
		// и push), иначе уведомления не создавались бы вообще.
		s.directNotify(ctx, event)
	}
	if s.hub != nil {
		if pm, err := s.toPublic(ctx, msg); err == nil {
			if participants, perr := s.chats.Participants(ctx, msg.ChatID); perr == nil {
				s.hub.SendToUsers(participants, ws.Outbound{Type: "message.new", Payload: pm})
			}
		}
	}
	if s.webhooks != nil {
		s.webhooks.Send("message.created", event)
	}
	if s.botDispatch != nil {
		s.botDispatch(ctx, msg)
	}
}

// ExpireMessages скрывает и рассылает события для истёкших исчезающих сообщений.
// Вызывается периодически из фонового воркера.
func (s *MessageService) ExpireMessages(ctx context.Context) (int, error) {
	expired, err := s.repo.ExpireMessages(ctx, time.Now())
	if err != nil {
		return 0, err
	}
	for i := range expired {
		msg := &expired[i]
		s.invalidateAfterChange(ctx, msg.ChatID)
		if s.hub != nil {
			if participants, perr := s.chats.Participants(ctx, msg.ChatID); perr == nil {
				payload := map[string]interface{}{
					"chat_id":         msg.ChatID,
					"message_id":      msg.ID,
					"deleted_for_all": true,
					"expired":         true,
				}
				s.hub.SendToUsers(participants, ws.Outbound{Type: "message.expired", Payload: payload})
				s.hub.SendToUsers(participants, ws.Outbound{Type: "message.deleted", Payload: payload})
			}
		}
	}
	return len(expired), nil
}

// PublishDueScheduled публикует все отложенные сообщения, время которых наступило.
// Вызывается периодически из фонового воркера.
func (s *MessageService) PublishDueScheduled(ctx context.Context) (int, error) {
	due, err := s.repo.DueScheduled(ctx, time.Now())
	if err != nil {
		return 0, err
	}
	count := 0
	for _, msg := range due {
		msg.Status = domain.StatusSent
		msg.ScheduledAt = nil
		if err := s.repo.Update(ctx, &msg); err != nil {
			log.Error().Err(err).Msg("scheduled message publish failed")
			continue
		}
		s.invalidateAfterChange(ctx, msg.ChatID)
		if err := s.chats.Touch(ctx, msg.ChatID); err != nil {
			log.Warn().Err(err).Msg("could not touch chat for scheduled message")
		}
		s.deliver(ctx, &msg)
		count++
	}
	return count, nil
}

// List returns messages for a chat (access-checked), с реакциями/закрепами/ответами.
// Результат кэшируется в Redis по ключу страницы.
func (s *MessageService) List(ctx context.Context, chatID, userID string, limit, offset int) ([]domain.PublicMessage, error) {
	if err := s.requireChatParticipant(ctx, chatID, userID); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	if s.redis != nil {
		if raw, ok2, _ := s.redis.Get(ctx, msgListKey(chatID, limit, offset)); ok2 {
			var cached []domain.PublicMessage
			if err := json.Unmarshal([]byte(raw), &cached); err == nil {
				return cached, nil
			}
		}
	}
	msgs, err := s.repo.List(ctx, chatID, limit, offset)
	if err != nil {
		return nil, err
	}
	out, err := s.toPublicBulk(ctx, msgs)
	if err != nil {
		return nil, err
	}
	if s.redis != nil {
		if data, err := json.Marshal(out); err == nil {
			_ = s.redis.Set(ctx, msgListKey(chatID, limit, offset), string(data), 30*time.Second)
		}
	}
	return out, nil
}

// Edit updates the text of a message (sender only). Editing is allowed only
// within the configured window after the message was created.
func (s *MessageService) Edit(ctx context.Context, messageID, userID, text string) (*domain.PublicMessage, error) {
	msg, err := s.repo.Get(ctx, messageID)
	if err != nil {
		return nil, err
	}
	if msg.SenderID != userID {
		return nil, ErrForbidden
	}
	if s.msgCfg.EditWindow > 0 && time.Since(msg.CreatedAt) > s.msgCfg.EditWindow {
		return nil, errors.New("edit window expired")
	}
	now := time.Now()
	msg.Text = text
	msg.EditedAt = &now
	msg.EditVersion++
	if err := s.repo.Update(ctx, msg); err != nil {
		return nil, err
	}
	s.invalidateAfterChange(ctx, msg.ChatID)
	if s.hub != nil {
		if pm, err := s.toPublic(ctx, msg); err == nil {
			if participants, perr := s.chats.Participants(ctx, msg.ChatID); perr == nil {
				s.hub.SendToUsers(participants, ws.Outbound{Type: "message.edited", Payload: pm})
			}
		}
	}
	return s.toPublic(ctx, msg)
}

// Delete soft-deletes a message (sender only).
func (s *MessageService) Delete(ctx context.Context, messageID, userID string) error {
	msg, err := s.repo.Get(ctx, messageID)
	if err != nil {
		return err
	}
	if msg.SenderID != userID {
		return ErrForbidden
	}
	now := time.Now()
	msg.DeletedAt = &now
	if err := s.repo.Update(ctx, msg); err != nil {
		return err
	}
	s.invalidateAfterChange(ctx, msg.ChatID)
	s.emitMessageDeleted(ctx, msg, userID, false)
	return nil
}

// Get returns a single message. Запросить может только участник чата.
func (s *MessageService) Get(ctx context.Context, messageID, userID string) (*domain.PublicMessage, error) {
	msg, err := s.repo.Get(ctx, messageID)
	if err != nil {
		return nil, err
	}
	ok, err := s.chats.IsParticipant(ctx, msg.ChatID, userID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrForbidden
	}
	return s.toPublic(ctx, msg)
}

// MarkRead records read receipts for the given messages and notifies the chat.
func (s *MessageService) MarkRead(ctx context.Context, chatID, userID string, ids []string) error {
	_, err := s.MarkReadCount(ctx, chatID, userID, ids)
	return err
}

// MarkReadCount records read receipts for messages belonging to the chat and
// returns how many messages were newly updated. It notifies all participants
// with message.read and invalidates caches.
func (s *MessageService) MarkReadCount(ctx context.Context, chatID, userID string, ids []string) (int, error) {
	if err := s.requireChatParticipant(ctx, chatID, userID); err != nil {
		return 0, err
	}
	valid, err := s.repo.FilterIDsInChat(ctx, chatID, ids)
	if err != nil {
		return 0, err
	}
	if len(valid) == 0 {
		return 0, nil
	}
	if err := s.repo.SaveReadReceipts(ctx, userID, valid); err != nil {
		return 0, err
	}
	s.invalidateAfterChange(ctx, chatID)
	s.notifyRead(ctx, chatID, userID, valid)
	return len(valid), nil
}

// notifyRead рассылает событие message.read участникам чата.
func (s *MessageService) notifyRead(ctx context.Context, chatID, userID string, ids []string) {
	if s.hub == nil || len(ids) == 0 {
		return
	}
	participants, err := s.chats.Participants(ctx, chatID)
	if err != nil {
		return
	}
	for _, id := range ids {
		s.hub.SendToUsers(participants, ws.Outbound{
			Type: "message.read",
			Payload: map[string]interface{}{
				"chat_id":    chatID,
				"message_id": id,
				"user_id":    userID,
				"reader_id":  userID,
			},
		})
	}
}

// UnreadCount returns how many messages the user has not read in a chat.
func (s *MessageService) UnreadCount(ctx context.Context, chatID, userID string) (int64, error) {
	return s.repo.CountUnread(ctx, chatID, userID)
}

// MarkReadOne marks a single message as read by the user (resolves chat automatically).
func (s *MessageService) MarkReadOne(ctx context.Context, userID, messageID string) error {
	msg, err := s.repo.Get(ctx, messageID)
	if err != nil {
		return err
	}
	_, err = s.MarkReadCount(ctx, msg.ChatID, userID, []string{messageID})
	return err
}

// ListPinned возвращает закреплённые сообщения чата.
func (s *MessageService) ListPinned(ctx context.Context, userID, chatID string, limit int) ([]domain.PublicMessage, error) {
	if err := s.requireChatParticipant(ctx, chatID, userID); err != nil {
		return nil, err
	}
	msgs, err := s.repo.ListPinned(ctx, chatID, limit)
	if err != nil {
		return nil, err
	}
	return s.toPublicBulk(ctx, msgs)
}

// ClearHistory мягко удаляет всю историю сообщений чата.
func (s *MessageService) ClearHistory(ctx context.Context, userID, chatID string) error {
	if err := s.requireChatParticipant(ctx, chatID, userID); err != nil {
		return err
	}
	if err := s.repo.DeleteAll(ctx, chatID); err != nil {
		return err
	}
	s.invalidateAfterChange(ctx, chatID)
	return nil
}

// ListMedia возвращает медиа-сообщения чата.
func (s *MessageService) ListMedia(ctx context.Context, userID, chatID string, limit int) ([]domain.PublicMessage, error) {
	if err := s.requireChatParticipant(ctx, chatID, userID); err != nil {
		return nil, err
	}
	msgs, err := s.repo.ListMedia(ctx, chatID, limit)
	if err != nil {
		return nil, err
	}
	return s.toPublicBulk(ctx, msgs)
}

// DeleteForAll удаляет сообщение для всех участников (sender или admin/owner чата).
// Удаление для всех возможно только в пределах окна после создания сообщения.
func (s *MessageService) DeleteForAll(ctx context.Context, chatID, messageID, requester string) error {
	if err := s.requireChatParticipant(ctx, chatID, requester); err != nil {
		return err
	}
	msg, err := s.repo.Get(ctx, messageID)
	if err != nil {
		return err
	}
	if msg.ChatID != chatID {
		return msgrepo.ErrMessageNotFound
	}
	if msg.SenderID != requester {
		admin, err := s.chats.IsAdmin(ctx, chatID, requester)
		if err != nil {
			return err
		}
		if !admin {
			return ErrForbidden
		}
	}
	if s.msgCfg.DeleteForAllWindow > 0 && time.Since(msg.CreatedAt) > s.msgCfg.DeleteForAllWindow {
		return errors.New("delete-for-all window expired")
	}
	now := time.Now()
	msg.DeletedForAllAt = &now
	if err := s.repo.Update(ctx, msg); err != nil {
		return err
	}
	s.invalidateAfterChange(ctx, chatID)
	if s.hub != nil {
		if participants, perr := s.chats.Participants(ctx, chatID); perr == nil {
			payload := map[string]interface{}{
				"chat_id":    chatID,
				"message_id": messageID,
				"user_id":    requester,
			}
			s.hub.SendToUsers(participants, ws.Outbound{Type: "message.deleted_for_all", Payload: payload})
			deleted := map[string]interface{}{
				"chat_id":         chatID,
				"message_id":      messageID,
				"user_id":         requester,
				"deleted_for_all": true,
			}
			if msg.DeletedForAllAt != nil {
				deleted["deleted_for_all_at"] = msg.DeletedForAllAt.UTC().Format(time.RFC3339)
			}
			s.hub.SendToUsers(participants, ws.Outbound{Type: "message.deleted", Payload: deleted})
		}
	}
	return nil
}

// React добавляет/обновляет реакцию пользователя на сообщение.
func (s *MessageService) React(ctx context.Context, messageID, userID, emoji string) error {
	msg, err := s.repo.Get(ctx, messageID)
	if err != nil {
		return err
	}
	ok, err := s.chats.IsParticipant(ctx, msg.ChatID, userID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrForbidden
	}
	if err := s.repo.UpsertReaction(ctx, &domain.Reaction{MessageID: messageID, UserID: userID, Emoji: emoji}); err != nil {
		return err
	}
	s.invalidateMsgCache(ctx, msg.ChatID)
	s.emitReaction(ctx, msg.ChatID, messageID, userID, emoji, "add")
	return nil
}

// RemoveReaction удаляет реакцию пользователя.
func (s *MessageService) RemoveReaction(ctx context.Context, messageID, userID, emoji string) error {
	msg, err := s.repo.Get(ctx, messageID)
	if err != nil {
		return err
	}
	ok, err := s.chats.IsParticipant(ctx, msg.ChatID, userID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrForbidden
	}
	if err := s.repo.DeleteReaction(ctx, messageID, userID, emoji); err != nil {
		return err
	}
	s.invalidateMsgCache(ctx, msg.ChatID)
	s.emitReaction(ctx, msg.ChatID, messageID, userID, emoji, "remove")
	return nil
}

func (s *MessageService) emitReaction(ctx context.Context, chatID, messageID, userID, emoji, action string) {
	if s.hub == nil {
		return
	}
	participants, err := s.chats.Participants(ctx, chatID)
	if err != nil {
		return
	}
	reactions, err := s.repo.ReactionsSummary(ctx, messageID)
	if err != nil || reactions == nil {
		reactions = []domain.ReactionSummary{}
	}
	s.hub.SendToUsers(participants, ws.Outbound{
		Type: "message.reaction",
		Payload: map[string]interface{}{
			"chat_id":    chatID,
			"message_id": messageID,
			"emoji":      emoji,
			"user_id":    userID,
			"action":     action,
			"reactions":  reactions,
		},
	})
}

// ListReactions возвращает агрегированные реакции по сообщению.
func (s *MessageService) ListReactions(ctx context.Context, messageID string) ([]domain.ReactionSummary, error) {
	reactions, err := s.repo.ReactionsSummary(ctx, messageID)
	if err != nil {
		return nil, err
	}
	if reactions == nil {
		reactions = []domain.ReactionSummary{}
	}
	return reactions, nil
}

// Pin закрепляет сообщение в чате (участник чата).
func (s *MessageService) Pin(ctx context.Context, chatID, messageID, userID string) error {
	if err := s.requireChatParticipant(ctx, chatID, userID); err != nil {
		return err
	}
	msg, err := s.repo.Get(ctx, messageID)
	if err != nil {
		return err
	}
	if msg.ChatID != chatID {
		return msgrepo.ErrMessageNotFound
	}
	if err := s.repo.Pin(ctx, chatID, messageID, userID); err != nil {
		return err
	}
	s.invalidateMsgCache(ctx, chatID)
	s.emitPinEvent(ctx, "message.pinned", chatID, messageID, userID, true)
	return nil
}

// Unpin снимает закрепление сообщения.
func (s *MessageService) Unpin(ctx context.Context, chatID, messageID, userID string) error {
	if err := s.requireChatParticipant(ctx, chatID, userID); err != nil {
		return err
	}
	msg, err := s.repo.Get(ctx, messageID)
	if err != nil {
		return err
	}
	if msg.ChatID != chatID {
		return msgrepo.ErrMessageNotFound
	}
	if err := s.repo.Unpin(ctx, chatID, messageID); err != nil {
		return err
	}
	s.invalidateMsgCache(ctx, chatID)
	s.emitPinEvent(ctx, "message.unpinned", chatID, messageID, userID, false)
	return nil
}

func (s *MessageService) emitPinEvent(ctx context.Context, eventType, chatID, messageID, userID string, pinned bool) {
	if s.hub == nil {
		return
	}
	if participants, err := s.chats.Participants(ctx, chatID); err == nil {
		s.hub.SendToUsers(participants, ws.Outbound{
			Type: eventType,
			Payload: map[string]interface{}{
				"chat_id":    chatID,
				"message_id": messageID,
				"user_id":    userID,
				"pinned":     pinned,
			},
		})
	}
}

// Forward создаёт копию сообщения в другом чате (доступно участнику целевого чата).
func (s *MessageService) Forward(ctx context.Context, messageID, userID, targetChatID string) (*domain.PublicMessage, error) {
	src, err := s.repo.Get(ctx, messageID)
	if err != nil {
		return nil, err
	}
	if err := s.requireChatParticipant(ctx, targetChatID, userID); err != nil {
		return nil, err
	}
	copy := &domain.Message{
		ChatID:   targetChatID,
		SenderID: userID,
		Type:     src.Type,
		Text:     src.Text,
		MediaURL: src.MediaURL,
		Status:   domain.StatusSent,
	}
	if err := s.repo.Create(ctx, copy); err != nil {
		return nil, err
	}
	s.invalidateAfterChange(ctx, targetChatID)
	if err := s.chats.Touch(ctx, targetChatID); err != nil {
		log.Warn().Err(err).Msg("could not touch chat")
	}
	s.deliver(ctx, copy)
	return s.toPublic(ctx, copy)
}

// SearchInChat ищет текстовые сообщения в рамках чата.
func (s *MessageService) SearchInChat(ctx context.Context, chatID, userID, query string, limit int) ([]domain.PublicMessage, error) {
	if err := s.requireChatParticipant(ctx, chatID, userID); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	msgs, err := s.repo.SearchInChat(ctx, chatID, query, limit)
	if err != nil {
		return nil, err
	}
	return s.toPublicBulk(ctx, msgs)
}

// SearchGlobal ищет сообщения во всех чатах пользователя.
func (s *MessageService) SearchGlobal(ctx context.Context, userID, query string, limit int) ([]domain.PublicMessage, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	msgs, err := s.repo.SearchGlobal(ctx, userID, query, limit)
	if err != nil {
		return nil, err
	}
	return s.toPublicBulk(ctx, msgs)
}

// Typing уведомляет участников чата о том, что пользователь печатает.
func (s *MessageService) Typing(ctx context.Context, chatID, userID string) error {
	if err := s.requireChatParticipant(ctx, chatID, userID); err != nil {
		return err
	}
	participants, err := s.chats.Participants(ctx, chatID)
	if err != nil {
		return err
	}
	recipients := make([]string, 0, len(participants))
	for _, p := range participants {
		if p != userID {
			recipients = append(recipients, p)
		}
	}
	if s.hub != nil {
		s.hub.SendToUsers(recipients, ws.Outbound{
			Type: "message.typing",
			Payload: map[string]interface{}{
				"chat_id": chatID,
				"user_id": userID,
				"typing":  true,
			},
		})
	}
	return nil
}

// Recording уведомляет участников чата о том, что пользователь записывает
// аудио или видео (индикатор в реальном времени, аналог typing).
// recording=false останавливает индикатор; type — "audio" (по умолчанию) или "video".
func (s *MessageService) Recording(ctx context.Context, chatID, userID string, recording bool, mediaType string) error {
	if mediaType == "" {
		mediaType = "audio"
	}
	if mediaType != "audio" && mediaType != "video" {
		return ErrInvalidRecordingType
	}
	if err := s.requireChatParticipant(ctx, chatID, userID); err != nil {
		return err
	}
	participants, err := s.chats.Participants(ctx, chatID)
	if err != nil {
		return err
	}
	recipients := make([]string, 0, len(participants))
	for _, p := range participants {
		if p != userID {
			recipients = append(recipients, p)
		}
	}
	if s.hub != nil {
		s.hub.SendToUsers(recipients, ws.Outbound{
			Type: "message.recording",
			Payload: map[string]interface{}{
				"chat_id":   chatID,
				"user_id":   userID,
				"recording": recording,
				"type":      mediaType,
			},
		})
	}
	return nil
}

// --- Превью ссылок ---

func (s *MessageService) resolveLinkPreview(ctx context.Context, rawURL string, force bool) (*domain.LinkPreview, error) {
	if s.lpFetcher == nil {
		return nil, errors.New("link previews are disabled")
	}
	normalized := strings.TrimSpace(rawURL)
	hash := linkpreview.HashURL(normalized)
	cached, _ := s.repo.GetLinkPreview(ctx, hash)
	if !force && cached != nil && (cached.ExpiresAt == nil || cached.ExpiresAt.After(time.Now())) {
		return cached, nil
	}
	preview, err := s.lpFetcher.Fetch(ctx, normalized)
	if err != nil {
		if cached != nil {
			return cached, nil
		}
		return nil, err
	}
	exp := time.Now().Add(24 * time.Hour)
	rec := &domain.LinkPreview{
		URLHash:     hash,
		URL:         preview.URL,
		Title:       preview.Title,
		Description: preview.Description,
		ImageURL:    preview.ImageURL,
		SiteName:    preview.SiteName,
		Type:        preview.Type,
		FetchedAt:   time.Now(),
		ExpiresAt:   &exp,
	}
	if err := s.repo.UpsertLinkPreview(ctx, rec); err != nil {
		return nil, err
	}
	return rec, nil
}

// PreviewLink возвращает OpenGraph-превью ссылки (из кэша или загружает заново).
func (s *MessageService) PreviewLink(ctx context.Context, rawURL string, force bool) (*domain.LinkPreview, error) {
	if strings.TrimSpace(rawURL) == "" {
		return nil, errors.New("url is required")
	}
	return s.resolveLinkPreview(ctx, rawURL, force)
}

// --- Опросы ---

// CreatePoll создаёт сообщение-опрос в чате.
func (s *MessageService) CreatePoll(ctx context.Context, userID string, req domain.CreatePollRequest) (*domain.PublicMessage, error) {
	return s.Send(ctx, userID, domain.SendMessageRequest{
		ChatID: req.ChatID,
		Type:   string(domain.TypePoll),
		Text:   req.Question,
		Poll: &domain.CreatePollPayload{
			Question:  req.Question,
			Options:   req.Options,
			Multiple:  req.Multiple,
			Anonymous: req.Anonymous,
			ClosesAt:  req.ClosesAt,
		},
	})
}

func pollClosed(p *domain.Poll, now time.Time) bool {
	if p.ClosedAt != nil {
		return true
	}
	return p.ClosesAt != nil && !p.ClosesAt.After(now)
}

func buildPollResult(p *domain.Poll, votes []domain.PollVote, viewerID string) *domain.PollResult {
	res := &domain.PollResult{
		ID:        p.ID,
		MessageID: p.MessageID,
		ChatID:    p.ChatID,
		CreatorID: p.CreatorID,
		Question:  p.Question,
		Multiple:  p.Multiple,
		Anonymous: p.Anonymous,
		Closed:    pollClosed(p, time.Now()),
		CreatedAt: p.CreatedAt.UTC().Format(time.RFC3339),
		Options:   make([]domain.PollOptionResult, len(p.Options)),
		VotedByMe: []int{},
	}
	if p.ClosesAt != nil {
		c := p.ClosesAt.UTC().Format(time.RFC3339)
		res.ClosesAt = &c
	}
	for i, opt := range p.Options {
		res.Options[i] = domain.PollOptionResult{Index: i, Text: opt.Text}
	}
	for _, v := range votes {
		if v.OptionIndex < 0 || v.OptionIndex >= len(res.Options) {
			continue
		}
		res.Options[v.OptionIndex].Votes++
		res.TotalVotes++
		if viewerID != "" && v.UserID == viewerID {
			res.VotedByMe = append(res.VotedByMe, v.OptionIndex)
		}
	}
	return res
}

// GetPoll возвращает опрос с результатами (только участнику чата).
func (s *MessageService) GetPoll(ctx context.Context, pollID, userID string) (*domain.PollResult, error) {
	p, err := s.repo.GetPoll(ctx, pollID)
	if err != nil {
		return nil, err
	}
	if err := s.requireChatParticipant(ctx, p.ChatID, userID); err != nil {
		return nil, err
	}
	votes, err := s.repo.ListPollVotes(ctx, []string{p.ID})
	if err != nil {
		return nil, err
	}
	return buildPollResult(p, votes, userID), nil
}

// GetPollByMessage возвращает опрос, прикреплённый к сообщению.
func (s *MessageService) GetPollByMessage(ctx context.Context, messageID, userID string) (*domain.PollResult, error) {
	msg, err := s.repo.Get(ctx, messageID)
	if err != nil {
		return nil, err
	}
	if err := s.requireChatParticipant(ctx, msg.ChatID, userID); err != nil {
		return nil, err
	}
	if msg.PollID == nil || *msg.PollID == "" {
		return nil, msgrepo.ErrMessageNotFound
	}
	return s.GetPoll(ctx, *msg.PollID, userID)
}

// VotePoll голосует в опросе. Для одиночного выбора предыдущий голос
// заменяется, для множественного — вариант переключается.
func (s *MessageService) VotePoll(ctx context.Context, pollID, userID string, optionIndex int) (*domain.PollResult, error) {
	p, err := s.repo.GetPoll(ctx, pollID)
	if err != nil {
		return nil, err
	}
	if err := s.requireChatParticipant(ctx, p.ChatID, userID); err != nil {
		return nil, err
	}
	if pollClosed(p, time.Now()) {
		return nil, errors.New("poll is closed")
	}
	if optionIndex < 0 || optionIndex >= len(p.Options) {
		return nil, errors.New("invalid option_index")
	}
	existing, err := s.repo.ListPollVotes(ctx, []string{p.ID})
	if err != nil {
		return nil, err
	}
	hasVoted := false
	for _, v := range existing {
		if v.UserID == userID && v.OptionIndex == optionIndex {
			hasVoted = true
			break
		}
	}
	if p.Multiple {
		if hasVoted {
			if err := s.repo.DeletePollVote(ctx, p.ID, userID, optionIndex); err != nil {
				return nil, err
			}
		} else if err := s.repo.AddPollVote(ctx, &domain.PollVote{PollID: p.ID, UserID: userID, OptionIndex: optionIndex}); err != nil {
			return nil, err
		}
	} else {
		if err := s.repo.DeleteUserPollVotes(ctx, p.ID, userID); err != nil {
			return nil, err
		}
		if !hasVoted {
			if err := s.repo.AddPollVote(ctx, &domain.PollVote{PollID: p.ID, UserID: userID, OptionIndex: optionIndex}); err != nil {
				return nil, err
			}
		}
	}
	s.invalidateMsgCache(ctx, p.ChatID)
	votes, err := s.repo.ListPollVotes(ctx, []string{p.ID})
	if err != nil {
		return nil, err
	}
	if s.hub != nil {
		if participants, perr := s.chats.Participants(ctx, p.ChatID); perr == nil {
			s.hub.SendToUsers(participants, ws.Outbound{
				Type:    "poll.updated",
				Payload: buildPollResult(p, votes, ""),
			})
		}
	}
	return buildPollResult(p, votes, userID), nil
}

// --- Проекция в публичный вид ---

func (s *MessageService) toPublic(ctx context.Context, m *domain.Message) (*domain.PublicMessage, error) {
	pm := &domain.PublicMessage{
		ID:        m.ID,
		ChatID:    m.ChatID,
		SenderID:  m.SenderID,
		Type:      m.Type,
		Text:      m.Text,
		MediaURL:  m.MediaURL,
		ReplyToID: m.ReplyToID,
		Status:    m.Status,
		CreatedAt: m.CreatedAt.Format(time.RFC3339),
	}
	if m.ScheduledAt != nil {
		st := m.ScheduledAt.Format(time.RFC3339)
		pm.ScheduledAt = &st
	}
	if m.EditedAt != nil {
		e := m.EditedAt.Format(time.RFC3339)
		pm.EditedAt = &e
	}
	pm.EditVersion = m.EditVersion
	if m.DeletedForAllAt != nil {
		d := m.DeletedForAllAt.Format(time.RFC3339)
		pm.DeletedForAllAt = &d
	}
	if m.ExpiresAt != nil {
		e := m.ExpiresAt.Format(time.RFC3339)
		pm.ExpiresAt = &e
	}
	pm.TTLSeconds = m.TTLSeconds
	if m.PreviewURLHash != "" {
		if preview, err := s.repo.GetLinkPreview(ctx, m.PreviewURLHash); err == nil && preview != nil {
			pm.Preview = preview
		}
	}
	if m.PollID != nil && *m.PollID != "" {
		if p, err := s.repo.GetPoll(ctx, *m.PollID); err == nil && p != nil {
			if votes, verr := s.repo.ListPollVotes(ctx, []string{p.ID}); verr == nil {
				pm.Poll = buildPollResult(p, votes, "")
			}
		}
	}

	if m.ReplyToID != nil && *m.ReplyToID != "" {
		if preview, err := s.repo.ReplyPreview(ctx, *m.ReplyToID); err == nil && preview != "" {
			pm.ReplyPreview = &preview
		}
	}
	if reactions, err := s.repo.ReactionsSummary(ctx, m.ID); err == nil && reactions != nil {
		pm.Reactions = reactions
	}
	if pm.Reactions == nil {
		pm.Reactions = []domain.ReactionSummary{}
	}
	pm.ReadBy = []string{}
	if receipts, err := s.repo.ReadReceipts(ctx, []string{m.ID}); err == nil {
		if readers := receipts[m.ID]; len(readers) > 0 {
			pm.ReadBy = readers
		}
	}
	applyReadState(pm, m.SenderID)
	if pinned, err := s.repo.IsPinned(ctx, m.ID); err == nil {
		pm.Pinned = pinned
	}
	return pm, nil
}

// toPublicBulk строит публичные проекции для списка сообщений за 3 пакетных
// запроса вместо 3*N отдельных (устраняет N+1 при выдаче истории чата).
func (s *MessageService) toPublicBulk(ctx context.Context, msgs []domain.Message) ([]domain.PublicMessage, error) {
	ids := make([]string, 0, len(msgs))
	replyIDs := make([]string, 0, len(msgs))
	for i := range msgs {
		ids = append(ids, msgs[i].ID)
		if msgs[i].ReplyToID != nil && *msgs[i].ReplyToID != "" {
			replyIDs = append(replyIDs, *msgs[i].ReplyToID)
		}
	}

	reactions, err := s.repo.ReactionsSummaryBulk(ctx, ids)
	if err != nil {
		return nil, err
	}
	pinned, err := s.repo.IsPinnedBulk(ctx, ids)
	if err != nil {
		return nil, err
	}
	receipts, err := s.repo.ReadReceipts(ctx, ids)
	if err != nil {
		return nil, err
	}
	replyMap := map[string]string{}
	if len(replyIDs) > 0 {
		replied, err := s.repo.MessagesByIDs(ctx, replyIDs)
		if err != nil {
			return nil, err
		}
		for id, m := range replied {
			if m.Type == domain.TypeText {
				replyMap[id] = m.Text
			} else {
				replyMap[id] = string(m.Type)
			}
		}
	}
	previewMap := map[string]*domain.LinkPreview{}
	for i := range msgs {
		h := msgs[i].PreviewURLHash
		if h == "" {
			continue
		}
		if _, ok := previewMap[h]; ok {
			continue
		}
		if preview, perr := s.repo.GetLinkPreview(ctx, h); perr == nil && preview != nil {
			previewMap[h] = preview
		}
	}
	pollIDs := make([]string, 0)
	for i := range msgs {
		if msgs[i].PollID != nil && *msgs[i].PollID != "" {
			pollIDs = append(pollIDs, *msgs[i].PollID)
		}
	}
	pollByMessage := map[string]*domain.Poll{}
	pollVotes := map[string][]domain.PollVote{}
	if len(pollIDs) > 0 {
		if polls, perr := s.repo.ListPollsByMessageIDs(ctx, ids); perr == nil {
			pollByMessage = polls
			if votes, verr := s.repo.ListPollVotes(ctx, pollIDs); verr == nil {
				for _, v := range votes {
					pollVotes[v.PollID] = append(pollVotes[v.PollID], v)
				}
			}
		}
	}

	out := make([]domain.PublicMessage, 0, len(msgs))
	for i := range msgs {
		m := &msgs[i]
		pm := domain.PublicMessage{
			ID:        m.ID,
			ChatID:    m.ChatID,
			SenderID:  m.SenderID,
			Type:      m.Type,
			Text:      m.Text,
			MediaURL:  m.MediaURL,
			ReplyToID: m.ReplyToID,
			Status:    m.Status,
			CreatedAt: m.CreatedAt.Format(time.RFC3339),
		}
		if m.ScheduledAt != nil {
			st := m.ScheduledAt.Format(time.RFC3339)
			pm.ScheduledAt = &st
		}
		if m.EditedAt != nil {
			e := m.EditedAt.Format(time.RFC3339)
			pm.EditedAt = &e
		}
		pm.EditVersion = m.EditVersion
		if m.DeletedForAllAt != nil {
			d := m.DeletedForAllAt.Format(time.RFC3339)
			pm.DeletedForAllAt = &d
		}
		if m.ExpiresAt != nil {
			e := m.ExpiresAt.Format(time.RFC3339)
			pm.ExpiresAt = &e
		}
		pm.TTLSeconds = m.TTLSeconds
		if m.PreviewURLHash != "" {
			pm.Preview = previewMap[m.PreviewURLHash]
		}
		if p, ok := pollByMessage[m.ID]; ok && p != nil {
			pm.Poll = buildPollResult(p, pollVotes[p.ID], "")
		}
		if m.ReplyToID != nil && *m.ReplyToID != "" {
			if preview, ok := replyMap[*m.ReplyToID]; ok {
				pm.ReplyPreview = &preview
			}
		}
		pm.Reactions = []domain.ReactionSummary{}
		if r, ok := reactions[m.ID]; ok && r != nil {
			pm.Reactions = r
		}
		pm.Pinned = pinned[m.ID]
		pm.ReadBy = []string{}
		if readers := receipts[m.ID]; len(readers) > 0 {
			pm.ReadBy = readers
		}
		applyReadState(&pm, m.SenderID)
		out = append(out, pm)
	}
	return out, nil
}

// applyReadState derives the public status from persisted read receipts.
func applyReadState(pm *domain.PublicMessage, senderID string) {
	if pm.Status == domain.StatusScheduled {
		return
	}
	read := false
	for _, uid := range pm.ReadBy {
		if uid != senderID {
			read = true
			break
		}
	}
	if read {
		pm.Status = domain.StatusRead
	} else if pm.Status == "" || pm.Status == domain.StatusRead {
		pm.Status = domain.StatusSent
	}
}

func isValidMessageType(t domain.MessageType) bool {
	switch t {
	case domain.TypeText, domain.TypeVoice, domain.TypeImage, domain.TypeVideo,
		domain.TypeDocument, domain.TypeGif, domain.TypeSticker, domain.TypePoll:
		return true
	}
	return false
}

func (s *MessageService) emitMessageDeleted(ctx context.Context, msg *domain.Message, userID string, forAll bool) {
	if s.hub == nil {
		return
	}
	participants, err := s.chats.Participants(ctx, msg.ChatID)
	if err != nil {
		return
	}
	payload := map[string]interface{}{
		"chat_id":         msg.ChatID,
		"message_id":      msg.ID,
		"user_id":         userID,
		"deleted_for_all": forAll,
	}
	if msg.DeletedAt != nil {
		payload["deleted_at"] = msg.DeletedAt.UTC().Format(time.RFC3339)
	}
	if msg.DeletedForAllAt != nil {
		payload["deleted_for_all_at"] = msg.DeletedForAllAt.UTC().Format(time.RFC3339)
	}
	s.hub.SendToUsers(participants, ws.Outbound{Type: "message.deleted", Payload: payload})
}
