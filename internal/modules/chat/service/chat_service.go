package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	authrepo "github.com/jeogram/messenger/internal/modules/auth/repository"
	"github.com/jeogram/messenger/internal/modules/chat/domain"
	"github.com/jeogram/messenger/internal/modules/chat/repository"
	mediadomain "github.com/jeogram/messenger/internal/modules/media/domain"
	mediaservice "github.com/jeogram/messenger/internal/modules/media/service"
	msgrepo "github.com/jeogram/messenger/internal/modules/message/repository"
	"github.com/jeogram/messenger/internal/pkg/cache"
	"github.com/jeogram/messenger/internal/pkg/realtime"
	"github.com/jeogram/messenger/internal/pkg/ws"
)

// ChatService implements chat use cases.
type ChatService struct {
	repo        *repository.ChatRepository
	redis       *cache.Redis
	broadcaster realtime.Broadcaster
	media       *mediaservice.MediaService
	msgs        *msgrepo.MessageRepository
	users       *authrepo.UserRepository
}

func NewChatService(repo *repository.ChatRepository, redis *cache.Redis) *ChatService {
	return &ChatService{repo: repo, redis: redis}
}

// SetBroadcaster attaches a realtime broadcaster used for chat events.
func (s *ChatService) SetBroadcaster(b realtime.Broadcaster) { s.broadcaster = b }

// SetMediaService attaches the media service used for chat avatar uploads.
func (s *ChatService) SetMediaService(m *mediaservice.MediaService) { s.media = m }

// SetMessageRepository attaches the message repository used for unread
// counters and last-message previews in chat lists.
func (s *ChatService) SetMessageRepository(r *msgrepo.MessageRepository) { s.msgs = r }

// SetUserRepository attaches the user repository used to enrich chat members.
func (s *ChatService) SetUserRepository(r *authrepo.UserRepository) { s.users = r }

// Ошибки сервиса чатов.
var (
	ErrForbidden = errors.New("forbidden: недостаточно прав")
)

// chatListKey returns the Redis key for a user's chat list.
func chatListKey(userID string) string { return "chats:user:" + userID }

// chatListKeyFiltered returns the cache key for a chat list with an optional
// archived filter.
func chatListKeyFiltered(userID string, archived *bool) string {
	if archived == nil {
		return chatListKey(userID)
	}
	if *archived {
		return chatListKey(userID) + ":archived:true"
	}
	return chatListKey(userID) + ":archived:false"
}

// invalidateUsers drops all cached chat-list variants for the given users.
func (s *ChatService) invalidateUsers(ctx context.Context, userIDs ...string) {
	if s.redis == nil || len(userIDs) == 0 {
		return
	}
	seen := make(map[string]bool, len(userIDs))
	keys := make([]string, 0, len(userIDs)*3)
	for _, id := range userIDs {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		base := chatListKey(id)
		keys = append(keys, base, base+":archived:true", base+":archived:false")
	}
	if len(keys) > 0 {
		_ = s.redis.Del(ctx, keys...)
	}
}

// invalidateChatListFor drops cached chat lists for all current participants
// of a chat plus any extra (e.g. removed) users.
func (s *ChatService) invalidateChatListFor(ctx context.Context, chatID string, extra ...string) {
	ids := append([]string{}, extra...)
	if parts, err := s.repo.Participants(ctx, chatID); err == nil {
		ids = append(ids, parts...)
	}
	s.invalidateUsers(ctx, ids...)
}

// invalidateChatList drops cached chat lists for all participants of a chat.
func (s *ChatService) invalidateChatList(ctx context.Context, chatID string) {
	s.invalidateChatListFor(ctx, chatID)
}

// broadcastChatSnapshot sends eventType with a per-recipient chat snapshot.
// When recipients is nil, all current chat participants are notified.
func (s *ChatService) broadcastChatSnapshot(ctx context.Context, chatID string, recipients []string, eventType string, extra map[string]interface{}) {
	if s.broadcaster == nil {
		return
	}
	chat, err := s.repo.Get(ctx, chatID)
	if err != nil {
		return
	}
	if len(recipients) == 0 {
		parts, err := s.repo.Participants(ctx, chatID)
		if err != nil {
			return
		}
		recipients = parts
	}
	seen := make(map[string]bool, len(recipients))
	for _, uid := range recipients {
		if uid == "" || seen[uid] {
			continue
		}
		seen[uid] = true
		pub, err := s.toPublicFor(ctx, chat, uid)
		if err != nil {
			continue
		}
		payload := map[string]interface{}{
			"chat_id": chatID,
			"chat":    pub,
		}
		for k, v := range extra {
			payload[k] = v
		}
		s.broadcaster.SendToUsers([]string{uid}, ws.Outbound{Type: eventType, Payload: payload})
	}
}

func generateInviteCode() string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err == nil {
		return hex.EncodeToString(b)
	}
	return fmt.Sprintf("%08x", uint32(time.Now().UnixNano()))
}

func uniqueIDs(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// CreatePrivateChat returns an existing 1:1 chat or creates one.
func (s *ChatService) CreatePrivateChat(ctx context.Context, initiator, other string) (*domain.PublicChat, error) {
	if initiator == other {
		return nil, errors.New("cannot create a private chat with yourself")
	}
	chat, err := s.repo.FindPrivateChat(ctx, initiator, other)
	created := false
	if errors.Is(err, repository.ErrChatNotFound) {
		now := time.Now()
		chat = &domain.Chat{Type: domain.ChatTypePrivate, Encryption: domain.EncNone, CreatedAt: now, UpdatedAt: now}
		if err := s.repo.Create(ctx, chat, []string{initiator, other}); err != nil {
			return nil, err
		}
		created = true
	} else if err != nil {
		return nil, err
	}
	s.invalidateChatListFor(ctx, chat.ID, initiator, other)
	if created {
		s.broadcastChatSnapshot(ctx, chat.ID, []string{initiator, other}, "chat.created", nil)
	}
	return s.toPublicFor(ctx, chat, initiator)
}

// CreateGroupChat creates a new group conversation including the creator.
// Создатель становится владельцем (owner) чата.
func (s *ChatService) CreateGroupChat(ctx context.Context, creator string, req domain.CreateGroupChatRequest) (*domain.PublicChat, error) {
	participants := uniqueIDs(append([]string{creator}, req.ParticipantIDs...))
	now := time.Now()
	chat := &domain.Chat{
		Type:        domain.ChatTypeGroup,
		Title:       req.Title,
		AvatarURL:   req.AvatarURL,
		Description: req.Description,
		InviteCode:  generateInviteCode(),
		Encryption:  domain.EncNone,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.repo.Create(ctx, chat, participants); err != nil {
		return nil, err
	}
	// Назначаем создателя владельцем.
	if err := s.repo.SetRole(ctx, chat.ID, creator, domain.RoleOwner); err != nil {
		return nil, err
	}
	s.invalidateChatListFor(ctx, chat.ID, participants...)
	s.broadcastChatSnapshot(ctx, chat.ID, participants, "chat.created", map[string]interface{}{"created_by": creator})
	return s.toPublicFor(ctx, chat, creator)
}

// UpdateChat меняет название/аватар группы (только admin/owner).
// Сигнатура сохранена для обратной совместимости; для описания используйте
// UpdateChatDetails.
func (s *ChatService) UpdateChat(ctx context.Context, chatID, requester, title, avatarURL string) (*domain.PublicChat, error) {
	var tp, ap *string
	if title != "" {
		tp = &title
	}
	if avatarURL != "" {
		ap = &avatarURL
	}
	return s.UpdateChatDetails(ctx, chatID, requester, tp, ap, nil)
}

// UpdateChatDetails обновляет название/аватар/описание группы (admin/owner).
func (s *ChatService) UpdateChatDetails(ctx context.Context, chatID, requester string, title, avatarURL, description *string) (*domain.PublicChat, error) {
	chat, err := s.repo.Get(ctx, chatID)
	if err != nil {
		return nil, err
	}
	admin, err := s.repo.IsAdmin(ctx, chatID, requester)
	if err != nil {
		return nil, err
	}
	if !admin {
		return nil, ErrForbidden
	}
	fields := make([]string, 0, 3)
	if title != nil {
		chat.Title = *title
		fields = append(fields, "title")
	}
	if avatarURL != nil {
		chat.AvatarURL = *avatarURL
		fields = append(fields, "avatar_url")
	}
	if description != nil {
		chat.Description = *description
		fields = append(fields, "description")
	}
	if len(fields) == 0 {
		return s.toPublicFor(ctx, chat, requester)
	}
	if err := s.repo.UpdateChat(ctx, chat); err != nil {
		return nil, err
	}
	s.invalidateChatList(ctx, chatID)
	s.broadcastChatSnapshot(ctx, chatID, nil, "chat.updated", map[string]interface{}{
		"updated_by": requester,
		"fields":     fields,
	})
	return s.toPublicFor(ctx, chat, requester)
}

// requireCanManageChat checks group admin rights, falling back to plain
// membership for private chats (used for chat avatar operations).
func (s *ChatService) requireCanManageChat(ctx context.Context, chat *domain.Chat, requester string) error {
	if chat.Type == domain.ChatTypeGroup || chat.Type == domain.ChatTypeChannel {
		admin, err := s.repo.IsAdmin(ctx, chat.ID, requester)
		if err != nil {
			return err
		}
		if !admin {
			return ErrForbidden
		}
		return nil
	}
	ok, err := s.repo.IsParticipant(ctx, chat.ID, requester)
	if err != nil {
		return err
	}
	if !ok {
		return repository.ErrNotParticipant
	}
	return nil
}

// UploadAvatar загружает аватар чата (для групп — только admin/owner).
func (s *ChatService) UploadAvatar(ctx context.Context, chatID, requester, contentType, filename string, data []byte) (*domain.PublicChat, error) {
	chat, err := s.repo.Get(ctx, chatID)
	if err != nil {
		return nil, err
	}
	if err := s.requireCanManageChat(ctx, chat, requester); err != nil {
		return nil, err
	}
	if s.media == nil {
		return nil, errors.New("media service unavailable")
	}
	rec, err := s.media.Save(ctx, requester, mediadomain.MediaAvatar, contentType, filename, data)
	if err != nil {
		return nil, err
	}
	old := chat.AvatarURL
	chat.AvatarURL = rec.URL
	if err := s.repo.UpdateChat(ctx, chat); err != nil {
		_ = s.media.Delete(ctx, rec.ID)
		return nil, err
	}
	if old != "" && old != rec.URL {
		_ = s.media.DeleteByURL(ctx, old)
	}
	s.invalidateChatList(ctx, chatID)
	s.broadcastChatSnapshot(ctx, chatID, nil, "chat.updated", map[string]interface{}{
		"updated_by": requester,
		"fields":     []string{"avatar_url"},
	})
	return s.toPublicFor(ctx, chat, requester)
}

// DeleteAvatar удаляет аватар чата (для групп — только admin/owner).
func (s *ChatService) DeleteAvatar(ctx context.Context, chatID, requester string) (*domain.PublicChat, error) {
	chat, err := s.repo.Get(ctx, chatID)
	if err != nil {
		return nil, err
	}
	if err := s.requireCanManageChat(ctx, chat, requester); err != nil {
		return nil, err
	}
	if chat.AvatarURL != "" {
		if s.media != nil {
			_ = s.media.DeleteByURL(ctx, chat.AvatarURL)
		}
		chat.AvatarURL = ""
		if err := s.repo.UpdateChat(ctx, chat); err != nil {
			return nil, err
		}
		s.invalidateChatList(ctx, chatID)
		s.broadcastChatSnapshot(ctx, chatID, nil, "chat.updated", map[string]interface{}{
			"updated_by": requester,
			"fields":     []string{"avatar_url"},
		})
	}
	return s.toPublicFor(ctx, chat, requester)
}

// Promote назначает пользователя администратором (только owner).
func (s *ChatService) Promote(ctx context.Context, chatID, requester, target string) error {
	if _, err := s.repo.Get(ctx, chatID); err != nil {
		return err
	}
	owner, err := s.repo.IsOwner(ctx, chatID, requester)
	if err != nil {
		return err
	}
	if !owner {
		return ErrForbidden
	}
	if err := s.repo.SetRole(ctx, chatID, target, domain.RoleAdmin); err != nil {
		return err
	}
	s.invalidateChatList(ctx, chatID)
	s.broadcastChatSnapshot(ctx, chatID, nil, "chat.updated", map[string]interface{}{
		"updated_by": requester,
		"user_id":    target,
		"role":       domain.RoleAdmin,
		"fields":     []string{"role"},
	})
	return nil
}

// Demote понижает администратора до участника (только owner).
func (s *ChatService) Demote(ctx context.Context, chatID, requester, target string) error {
	if _, err := s.repo.Get(ctx, chatID); err != nil {
		return err
	}
	owner, err := s.repo.IsOwner(ctx, chatID, requester)
	if err != nil {
		return err
	}
	if !owner {
		return ErrForbidden
	}
	if err := s.repo.SetRole(ctx, chatID, target, domain.RoleMember); err != nil {
		return err
	}
	s.invalidateChatList(ctx, chatID)
	s.broadcastChatSnapshot(ctx, chatID, nil, "chat.updated", map[string]interface{}{
		"updated_by": requester,
		"user_id":    target,
		"role":       domain.RoleMember,
		"fields":     []string{"role"},
	})
	return nil
}

// TransferOwner передаёт права владельца другому участнику (только owner).
func (s *ChatService) TransferOwner(ctx context.Context, chatID, requester, target string) (*domain.PublicChat, error) {
	if _, err := s.repo.Get(ctx, chatID); err != nil {
		return nil, err
	}
	owner, err := s.repo.IsOwner(ctx, chatID, requester)
	if err != nil {
		return nil, err
	}
	if !owner {
		return nil, ErrForbidden
	}
	ok, err := s.repo.IsParticipant(ctx, chatID, target)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, repository.ErrNotParticipant
	}
	if requester != target {
		if err := s.repo.TransferOwnership(ctx, chatID, target); err != nil {
			return nil, err
		}
		s.invalidateChatList(ctx, chatID)
		s.broadcastChatSnapshot(ctx, chatID, nil, "chat.updated", map[string]interface{}{
			"updated_by": requester,
			"owner_id":   target,
			"fields":     []string{"owner"},
		})
	}
	chat, err := s.repo.Get(ctx, chatID)
	if err != nil {
		return nil, err
	}
	return s.toPublicFor(ctx, chat, requester)
}

// RemoveParticipant удаляет участника из группы (admin/owner, нельзя удалить владельца).
func (s *ChatService) RemoveParticipant(ctx context.Context, chatID, requester, target string) error {
	if _, err := s.repo.Get(ctx, chatID); err != nil {
		return err
	}
	admin, err := s.repo.IsAdmin(ctx, chatID, requester)
	if err != nil {
		return err
	}
	if !admin {
		return ErrForbidden
	}
	isOwner, err := s.repo.IsOwner(ctx, chatID, target)
	if err != nil {
		return err
	}
	if isOwner {
		return errors.New("нельзя удалить владельца чата")
	}
	if err := s.repo.RemoveParticipant(ctx, chatID, target); err != nil {
		return err
	}
	s.invalidateChatListFor(ctx, chatID, target, requester)
	recipients, _ := s.repo.Participants(ctx, chatID)
	recipients = append(recipients, target, requester)
	s.broadcastChatSnapshot(ctx, chatID, recipients, "chat.participant_removed", map[string]interface{}{
		"user_id":    target,
		"removed_by": requester,
	})
	return nil
}

// ListChats returns all chats a user participates in (кэшируется в Redis).
func (s *ChatService) ListChats(ctx context.Context, userID string) ([]domain.PublicChat, error) {
	return s.ListChatsFiltered(ctx, userID, nil)
}

// ListChatsFiltered returns the user's chats, optionally filtered by the
// per-user archived flag. Results are cached per filter.
func (s *ChatService) ListChatsFiltered(ctx context.Context, userID string, archived *bool) ([]domain.PublicChat, error) {
	key := chatListKeyFiltered(userID, archived)
	if s.redis != nil {
		if raw, ok, _ := s.redis.Get(ctx, key); ok {
			var cached []domain.PublicChat
			if err := json.Unmarshal([]byte(raw), &cached); err == nil {
				if cached == nil {
					cached = []domain.PublicChat{}
				}
				return cached, nil
			}
		}
	}
	chats, err := s.repo.ListForUserFiltered(ctx, userID, archived)
	if err != nil {
		return nil, err
	}
	out := make([]domain.PublicChat, 0, len(chats))
	for i := range chats {
		p, err := s.toPublicFor(ctx, &chats[i], userID)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	if s.redis != nil {
		if data, err := json.Marshal(out); err == nil {
			_ = s.redis.Set(ctx, key, string(data), 60*time.Second)
		}
	}
	return out, nil
}

// SearchChats ищет чаты пользователя по названию.
func (s *ChatService) SearchChats(ctx context.Context, userID, query string, limit int) ([]domain.PublicChat, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	chats, err := s.repo.Search(ctx, userID, query, limit)
	if err != nil {
		return nil, err
	}
	out := make([]domain.PublicChat, 0, len(chats))
	for i := range chats {
		p, err := s.toPublicFor(ctx, &chats[i], userID)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, nil
}

// LeaveChat удаляет пользователя из чата. Если владелец покидает группу,
// владение передаётся следующему участнику (админу или самому раннему).
func (s *ChatService) LeaveChat(ctx context.Context, userID, chatID string) error {
	if _, err := s.requireParticipant(ctx, chatID, userID); err != nil {
		return err
	}
	newOwner := ""
	isOwner, err := s.repo.IsOwner(ctx, chatID, userID)
	if err != nil {
		return err
	}
	if isOwner {
		if candidate, cerr := s.repo.NextOwnerCandidate(ctx, chatID, userID); cerr == nil && candidate != "" {
			if terr := s.repo.TransferOwnership(ctx, chatID, candidate); terr == nil {
				newOwner = candidate
			}
		}
	}
	if err := s.repo.RemoveParticipant(ctx, chatID, userID); err != nil {
		return err
	}
	s.invalidateChatListFor(ctx, chatID, userID)
	extra := map[string]interface{}{"user_id": userID}
	if newOwner != "" {
		extra["new_owner_id"] = newOwner
	}
	recipients, _ := s.repo.Participants(ctx, chatID)
	recipients = append(recipients, userID)
	s.broadcastChatSnapshot(ctx, chatID, recipients, "chat.left", extra)
	return nil
}

// requireParticipant loads the chat (ErrChatNotFound for a missing chat) and
// verifies the user belongs to it (ErrNotParticipant otherwise).
func (s *ChatService) requireParticipant(ctx context.Context, chatID, userID string) (*domain.Chat, error) {
	chat, err := s.repo.Get(ctx, chatID)
	if err != nil {
		return nil, err
	}
	ok, err := s.repo.IsParticipant(ctx, chatID, userID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, repository.ErrNotParticipant
	}
	return chat, nil
}

// EnableE2EE переводит чат в режим сквозного шифрования (E2EE). Сервер
// становится "слепым" — он хранит только зашифрованный ciphertext сообщений.
// Включить может любой участник чата (обычно по взаимному согласию).
func (s *ChatService) EnableE2EE(ctx context.Context, chatID, userID string) (*domain.PublicChat, error) {
	if _, err := s.requireParticipant(ctx, chatID, userID); err != nil {
		return nil, err
	}
	if err := s.repo.SetEncryption(ctx, chatID, domain.EncE2EE); err != nil {
		return nil, err
	}
	s.invalidateChatList(ctx, chatID)
	s.broadcastChatSnapshot(ctx, chatID, nil, "chat.updated", map[string]interface{}{
		"updated_by": userID,
		"fields":     []string{"encryption"},
	})
	return s.GetChat(ctx, chatID, userID)
}

// AddParticipant adds a user to a group chat (admin/owner only).
func (s *ChatService) AddParticipant(ctx context.Context, chatID, userID, requester string) (*domain.PublicChat, error) {
	if _, err := s.repo.Get(ctx, chatID); err != nil {
		return nil, err
	}
	admin, err := s.repo.IsAdmin(ctx, chatID, requester)
	if err != nil {
		return nil, err
	}
	if !admin {
		return nil, ErrForbidden
	}
	if s.users != nil {
		if _, err := s.users.GetByID(ctx, userID); err != nil {
			return nil, err
		}
	}
	already, err := s.repo.IsParticipant(ctx, chatID, userID)
	if err != nil {
		return nil, err
	}
	if !already {
		if err := s.repo.AddParticipant(ctx, chatID, userID); err != nil {
			return nil, err
		}
		s.invalidateChatListFor(ctx, chatID, userID)
		s.broadcastChatSnapshot(ctx, chatID, nil, "chat.participant_added", map[string]interface{}{
			"user_id":  userID,
			"added_by": requester,
		})
	}
	chat, err := s.repo.Get(ctx, chatID)
	if err != nil {
		return nil, err
	}
	return s.toPublicFor(ctx, chat, requester)
}

// GetChat возвращает информацию о чате (с проверкой доступа).
func (s *ChatService) GetChat(ctx context.Context, chatID, requester string) (*domain.PublicChat, error) {
	chat, err := s.requireParticipant(ctx, chatID, requester)
	if err != nil {
		return nil, err
	}
	return s.toPublicFor(ctx, chat, requester)
}

// Members returns detailed chat participants (profile fields + role).
func (s *ChatService) Members(ctx context.Context, chatID, requester string) ([]domain.ChatMember, error) {
	if _, err := s.requireParticipant(ctx, chatID, requester); err != nil {
		return nil, err
	}
	detailed, err := s.repo.ParticipantsDetailed(ctx, chatID)
	if err != nil {
		return nil, err
	}
	return s.buildMembers(ctx, detailed), nil
}

func (s *ChatService) buildMembers(ctx context.Context, detailed []domain.ChatParticipant) []domain.ChatMember {
	out := make([]domain.ChatMember, 0, len(detailed))
	if len(detailed) == 0 {
		return out
	}
	type memberInfo struct {
		username    string
		displayName string
		avatarURL   string
	}
	profiles := make(map[string]memberInfo, len(detailed))
	if s.users != nil {
		ids := make([]string, 0, len(detailed))
		for _, cp := range detailed {
			ids = append(ids, cp.UserID)
		}
		if users, err := s.users.GetByIDs(ctx, ids); err == nil {
			for _, u := range users {
				profiles[u.ID] = memberInfo{username: u.Username, displayName: u.DisplayName, avatarURL: u.AvatarURL}
			}
		}
	}
	for _, cp := range detailed {
		m := domain.ChatMember{
			UserID:   cp.UserID,
			Role:     cp.Role,
			JoinedAt: cp.JoinedAt.UTC().Format(time.RFC3339),
		}
		if info, ok := profiles[cp.UserID]; ok {
			m.Username = info.username
			m.DisplayName = info.displayName
			m.AvatarURL = info.avatarURL
		}
		out = append(out, m)
	}
	return out
}

// SetPinned закрепляет/открепляет чат для пользователя.
func (s *ChatService) SetPinned(ctx context.Context, chatID, userID string, pinned bool) (*domain.PublicChat, error) {
	chat, err := s.requireParticipant(ctx, chatID, userID)
	if err != nil {
		return nil, err
	}
	if err := s.repo.SetPinned(ctx, chatID, userID, pinned); err != nil {
		return nil, err
	}
	s.invalidateUsers(ctx, userID)
	event := "chat.unpinned"
	if pinned {
		event = "chat.pinned"
	}
	s.broadcastChatSnapshot(ctx, chatID, []string{userID}, event, map[string]interface{}{
		"user_id": userID,
		"pinned":  pinned,
	})
	return s.toPublicFor(ctx, chat, userID)
}

// SetArchived архивирует/разархивирует чат для пользователя.
func (s *ChatService) SetArchived(ctx context.Context, chatID, userID string, archived bool) (*domain.PublicChat, error) {
	chat, err := s.requireParticipant(ctx, chatID, userID)
	if err != nil {
		return nil, err
	}
	if err := s.repo.SetArchived(ctx, chatID, userID, archived); err != nil {
		return nil, err
	}
	s.invalidateUsers(ctx, userID)
	event := "chat.unarchived"
	if archived {
		event = "chat.archived"
	}
	s.broadcastChatSnapshot(ctx, chatID, []string{userID}, event, map[string]interface{}{
		"user_id":  userID,
		"archived": archived,
	})
	return s.toPublicFor(ctx, chat, userID)
}

// EnsureInviteCode возвращает (при необходимости создаёт) код приглашения
// группового чата.
func (s *ChatService) EnsureInviteCode(ctx context.Context, chatID, requester string) (string, error) {
	chat, err := s.repo.Get(ctx, chatID)
	if err != nil {
		return "", err
	}
	ok, err := s.repo.IsParticipant(ctx, chatID, requester)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", repository.ErrNotParticipant
	}
	if chat.Type != domain.ChatTypeGroup {
		return "", errors.New("invite codes are only supported for group chats")
	}
	if chat.InviteCode != "" {
		return chat.InviteCode, nil
	}
	code := generateInviteCode()
	if err := s.repo.SetInviteCode(ctx, chatID, code); err != nil {
		return "", err
	}
	chat.InviteCode = code
	s.invalidateChatList(ctx, chatID)
	s.broadcastChatSnapshot(ctx, chatID, nil, "chat.updated", map[string]interface{}{
		"updated_by":  requester,
		"invite_code": code,
		"fields":      []string{"invite_code"},
	})
	return code, nil
}

// JoinByInviteCode добавляет пользователя в групповой чат по коду приглашения.
func (s *ChatService) JoinByInviteCode(ctx context.Context, userID, code string) (*domain.PublicChat, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, errors.New("invite_code is required")
	}
	chat, err := s.repo.FindByInviteCode(ctx, code)
	if err != nil {
		return nil, err
	}
	already, err := s.repo.IsParticipant(ctx, chat.ID, userID)
	if err != nil {
		return nil, err
	}
	if !already {
		if err := s.repo.AddParticipant(ctx, chat.ID, userID); err != nil {
			return nil, err
		}
		s.invalidateChatListFor(ctx, chat.ID, userID)
		s.broadcastChatSnapshot(ctx, chat.ID, nil, "chat.participant_added", map[string]interface{}{
			"user_id":  userID,
			"added_by": userID,
			"joined":   true,
		})
	}
	return s.toPublicFor(ctx, chat, userID)
}

// MuteChat toggles the mute flag for the requester in the given chat.
func (s *ChatService) MuteChat(ctx context.Context, userID, chatID string, muted bool) error {
	if _, err := s.requireParticipant(ctx, chatID, userID); err != nil {
		return err
	}
	if err := s.repo.SetMuted(ctx, chatID, userID, muted); err != nil {
		return err
	}
	s.invalidateUsers(ctx, userID)
	s.broadcastChatSnapshot(ctx, chatID, []string{userID}, "chat.updated", map[string]interface{}{
		"updated_by": userID,
		"user_id":    userID,
		"muted":      muted,
		"fields":     []string{"muted"},
	})
	return nil
}

func (s *ChatService) Participants(ctx context.Context, chatID, requester string) ([]string, error) {
	if _, err := s.requireParticipant(ctx, chatID, requester); err != nil {
		return nil, err
	}
	return s.repo.Participants(ctx, chatID)
}

// --- Каналы ---

func normalizeChannelUsername(raw string) (string, error) {
	u := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "@")))
	if u == "" {
		return "", nil
	}
	if len(u) < 4 || len(u) > 32 {
		return "", errors.New("username must be 4-32 characters")
	}
	for _, r := range u {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' {
			return "", errors.New("username may contain only a-z, 0-9 and _")
		}
	}
	return u, nil
}

func (s *ChatService) ensureUsernameFree(ctx context.Context, username, chatID string) error {
	if username == "" {
		return nil
	}
	existing, err := s.repo.FindByUsername(ctx, username)
	if err == nil && existing != nil && existing.ID != chatID {
		return errors.New("username is already taken")
	}
	if err != nil && !errors.Is(err, repository.ErrChatNotFound) {
		return err
	}
	return nil
}

// CreateChannel создаёт публичный канал; создатель становится владельцем.
func (s *ChatService) CreateChannel(ctx context.Context, creator string, req domain.CreateChannelRequest) (*domain.PublicChat, error) {
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return nil, errors.New("title is required")
	}
	if req.DefaultTTLSeconds < 0 {
		return nil, errors.New("default_ttl_seconds must be >= 0")
	}
	username, err := normalizeChannelUsername(req.Username)
	if err != nil {
		return nil, err
	}
	if err := s.ensureUsernameFree(ctx, username, ""); err != nil {
		return nil, err
	}
	now := time.Now()
	chat := &domain.Chat{
		Type:              domain.ChatTypeChannel,
		Title:             title,
		Description:       req.Description,
		Username:          username,
		InviteCode:        generateInviteCode(),
		DefaultTTLSeconds: req.DefaultTTLSeconds,
		Encryption:        domain.EncNone,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	if err := s.repo.Create(ctx, chat, []string{creator}); err != nil {
		return nil, err
	}
	if err := s.repo.SetRole(ctx, chat.ID, creator, domain.RoleOwner); err != nil {
		return nil, err
	}
	s.invalidateChatListFor(ctx, chat.ID, creator)
	s.broadcastChatSnapshot(ctx, chat.ID, []string{creator}, "chat.created", map[string]interface{}{"created_by": creator})
	return s.toPublicFor(ctx, chat, creator)
}

// resolveChannel находит канал по UUID или @username.
func (s *ChatService) resolveChannel(ctx context.Context, idOrUsername string) (*domain.Chat, error) {
	ref := strings.TrimSpace(idOrUsername)
	if ref == "" {
		return nil, repository.ErrChatNotFound
	}
	// На PostgreSQL колонка id имеет тип uuid, поэтому запрос с "@username"
	// без предварительной проверки формата UUID завершился бы ошибкой SQL.
	if _, err := uuid.Parse(ref); err == nil {
		chat, err := s.repo.Get(ctx, ref)
		if err == nil {
			return chat, nil
		}
		if !errors.Is(err, repository.ErrChatNotFound) {
			return nil, err
		}
	}
	username := strings.TrimPrefix(ref, "@")
	if username == "" || strings.HasPrefix(username, "@") {
		return nil, repository.ErrChatNotFound
	}
	chat, err := s.repo.FindByUsername(ctx, username)
	if err != nil {
		return nil, err
	}
	if chat.Type != domain.ChatTypeChannel {
		return nil, repository.ErrChatNotFound
	}
	return chat, nil
}

// GetChannel возвращает публичную информацию о канале (по id или username).
func (s *ChatService) GetChannel(ctx context.Context, idOrUsername, viewerID string) (*domain.PublicChat, error) {
	chat, err := s.resolveChannel(ctx, idOrUsername)
	if err != nil {
		return nil, err
	}
	if chat.Type != domain.ChatTypeChannel {
		return nil, repository.ErrChatNotFound
	}
	return s.toPublicFor(ctx, chat, viewerID)
}

// SearchChannels ищет публичные каналы по названию или username.
func (s *ChatService) SearchChannels(ctx context.Context, viewerID, query string, limit int) ([]domain.PublicChat, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	chats, err := s.repo.SearchChannels(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	out := make([]domain.PublicChat, 0, len(chats))
	for i := range chats {
		p, err := s.toPublicFor(ctx, &chats[i], viewerID)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, nil
}

// SubscribeChannel подписывает пользователя на канал.
func (s *ChatService) SubscribeChannel(ctx context.Context, idOrUsername, userID string) (*domain.PublicChat, error) {
	chat, err := s.resolveChannel(ctx, idOrUsername)
	if err != nil {
		return nil, err
	}
	if chat.Type != domain.ChatTypeChannel {
		return nil, repository.ErrChatNotFound
	}
	if ok, err := s.repo.IsParticipant(ctx, chat.ID, userID); err != nil {
		return nil, err
	} else if !ok {
		if err := s.repo.AddParticipant(ctx, chat.ID, userID); err != nil {
			return nil, err
		}
		s.invalidateChatListFor(ctx, chat.ID, userID)
		if s.broadcaster != nil {
			if pub, perr := s.toPublicFor(ctx, chat, ""); perr == nil {
				s.broadcaster.SendToUsers([]string{userID}, ws.Outbound{
					Type:    "chat.created",
					Payload: map[string]interface{}{"chat_id": chat.ID, "chat": pub},
				})
			}
		}
	}
	return s.toPublicFor(ctx, chat, userID)
}

// UnsubscribeChannel отписывает пользователя от канала (владелец не может отписаться).
func (s *ChatService) UnsubscribeChannel(ctx context.Context, idOrUsername, userID string) error {
	chat, err := s.resolveChannel(ctx, idOrUsername)
	if err != nil {
		return err
	}
	if chat.Type != domain.ChatTypeChannel {
		return repository.ErrChatNotFound
	}
	if ok, err := s.repo.IsOwner(ctx, chat.ID, userID); err == nil && ok {
		return errors.New("channel owner cannot unsubscribe")
	}
	return s.LeaveChat(ctx, userID, chat.ID)
}

// SetChannelUsername задаёт или меняет публичный @username канала.
func (s *ChatService) SetChannelUsername(ctx context.Context, chatID, requester, username string) (*domain.PublicChat, error) {
	chat, err := s.repo.Get(ctx, chatID)
	if err != nil {
		return nil, err
	}
	if chat.Type != domain.ChatTypeChannel {
		return nil, errors.New("chat is not a channel")
	}
	if err := s.requireCanManageChat(ctx, chat, requester); err != nil {
		return nil, err
	}
	normalized, err := normalizeChannelUsername(username)
	if err != nil {
		return nil, err
	}
	if normalized == "" {
		return nil, errors.New("username is required")
	}
	if err := s.ensureUsernameFree(ctx, normalized, chat.ID); err != nil {
		return nil, err
	}
	if err := s.repo.SetUsername(ctx, chat.ID, normalized); err != nil {
		return nil, err
	}
	chat.Username = normalized
	s.invalidateChatList(ctx, chat.ID)
	return s.toPublicFor(ctx, chat, requester)
}

// SetChannelTTL задаёт TTL исчезающих сообщений по умолчанию для чата/канала.
func (s *ChatService) SetChannelTTL(ctx context.Context, chatID, requester string, ttlSeconds int) (*domain.PublicChat, error) {
	if ttlSeconds < 0 {
		return nil, errors.New("default_ttl_seconds must be >= 0")
	}
	chat, err := s.repo.Get(ctx, chatID)
	if err != nil {
		return nil, err
	}
	if err := s.requireCanManageChat(ctx, chat, requester); err != nil {
		return nil, err
	}
	if err := s.repo.SetDefaultTTL(ctx, chat.ID, ttlSeconds); err != nil {
		return nil, err
	}
	chat.DefaultTTLSeconds = ttlSeconds
	s.invalidateChatList(ctx, chat.ID)
	return s.toPublicFor(ctx, chat, requester)
}

// toPublic converts a chat to its public projection without a viewer
// (per-user flags/counters are zeroed).
func (s *ChatService) toPublic(ctx context.Context, chat *domain.Chat) (*domain.PublicChat, error) {
	return s.toPublicFor(ctx, chat, "")
}

// toPublicFor converts a chat to its public projection enriched with the
// viewer's per-user flags, unread counter, last message and member details.
func (s *ChatService) toPublicFor(ctx context.Context, chat *domain.Chat, viewerID string) (*domain.PublicChat, error) {
	parts, err := s.repo.Participants(ctx, chat.ID)
	if err != nil {
		return nil, err
	}
	encryption := chat.Encryption
	if encryption == "" {
		encryption = domain.EncNone
	}
	pub := &domain.PublicChat{
		ID:                chat.ID,
		Type:              chat.Type,
		Title:             chat.Title,
		AvatarURL:         chat.AvatarURL,
		Description:       chat.Description,
		InviteCode:        chat.InviteCode,
		Username:          chat.Username,
		DefaultTTLSeconds: chat.DefaultTTLSeconds,
		Encryption:        encryption,
		Participants:      parts,
		CreatedAt:         chat.CreatedAt.UTC().Format(time.RFC3339),
	}
	if chat.Type == domain.ChatTypeChannel {
		if n, err := s.repo.SubscriberCount(ctx, chat.ID); err == nil {
			pub.Subscribers = n
		}
	}
	if detailed, err := s.repo.ParticipantsDetailed(ctx, chat.ID); err == nil && len(detailed) > 0 {
		pub.Members = s.buildMembers(ctx, detailed)
	}
	if viewerID != "" {
		if cp, err := s.repo.GetParticipant(ctx, chat.ID, viewerID); err == nil {
			pub.Pinned = cp.Pinned
			pub.Archived = cp.Archived
			pub.Muted = cp.Muted
		}
		if s.msgs != nil {
			if unread, err := s.msgs.CountUnread(ctx, chat.ID, viewerID); err == nil {
				pub.UnreadCount = unread
			}
		}
	}
	if s.msgs != nil {
		if last, err := s.msgs.LastMessage(ctx, chat.ID); err == nil && last != nil {
			pub.LastMessage = &domain.LastMessage{
				ID:        last.ID,
				SenderID:  last.SenderID,
				Type:      string(last.Type),
				Text:      last.Text,
				MediaURL:  last.MediaURL,
				Status:    last.Status,
				CreatedAt: last.CreatedAt.UTC().Format(time.RFC3339),
			}
		}
	}
	return pub, nil
}
