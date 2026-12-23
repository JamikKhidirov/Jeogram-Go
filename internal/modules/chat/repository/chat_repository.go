package repository

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jeogram/messenger/internal/modules/chat/domain"
	"github.com/jeogram/messenger/internal/pkg/ids"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrChatNotFound indicates a missing chat.
var ErrChatNotFound = errors.New("chat not found")

// ErrNotParticipant indicates the user is not part of the chat.
var ErrNotParticipant = errors.New("user is not a participant of this chat")

// ChatRepository persists chats and participants.
type ChatRepository struct {
	db *gorm.DB
}

func NewChatRepository(db *gorm.DB) *ChatRepository {
	return &ChatRepository{db: db}
}

func (r *ChatRepository) Create(ctx context.Context, chat *domain.Chat, participants []string) error {
	chat.ID = uuid.NewString()
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(chat).Error; err != nil {
			return err
		}
		for _, uid := range participants {
			cp := domain.ChatParticipant{
				ChatID:   chat.ID,
				UserID:   uid,
				Role:     "member",
				JoinedAt: chat.CreatedAt,
			}
			if err := tx.Create(&cp).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// FindPrivateChat returns an existing 1:1 chat between two users, if any.
func (r *ChatRepository) FindPrivateChat(ctx context.Context, userA, userB string) (*domain.Chat, error) {
	var chat domain.Chat
	err := r.db.WithContext(ctx).
		Raw(`SELECT c.* FROM chats c
				JOIN chat_participants p1 ON p1.chat_id = c.id AND p1.user_id = ?
				JOIN chat_participants p2 ON p2.chat_id = c.id AND p2.user_id = ?
				WHERE c.type = 'private' LIMIT 1`, userA, userB).
		Scan(&chat).Error
	if err != nil {
		return nil, err
	}
	if chat.ID == "" {
		return nil, ErrChatNotFound
	}
	return &chat, nil
}

func (r *ChatRepository) Get(ctx context.Context, chatID string) (*domain.Chat, error) {
	if !ids.Valid(chatID) {
		return nil, ErrChatNotFound
	}
	var chat domain.Chat
	err := r.db.WithContext(ctx).Where("id = ?", chatID).First(&chat).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrChatNotFound
	}
	if err != nil {
		return nil, err
	}
	return &chat, nil
}

func (r *ChatRepository) ListForUser(ctx context.Context, userID string) ([]domain.Chat, error) {
	return r.ListForUserFiltered(ctx, userID, nil)
}

// ListForUserFiltered returns the user's chats, optionally filtered by archived flag.
func (r *ChatRepository) ListForUserFiltered(ctx context.Context, userID string, archived *bool) ([]domain.Chat, error) {
	var chats []domain.Chat
	q := r.db.WithContext(ctx).
		Joins("JOIN chat_participants cp ON cp.chat_id = chats.id").
		Where("cp.user_id = ?", userID)
	if archived != nil {
		q = q.Where("cp.archived = ?", *archived)
	}
	err := q.Order("chats.updated_at DESC").
		Find(&chats).Error
	return chats, err
}

// Search возвращает чаты пользователя, название которых содержит query.
func (r *ChatRepository) Search(ctx context.Context, userID, query string, limit int) ([]domain.Chat, error) {
	var chats []domain.Chat
	like := "%" + query + "%"
	err := r.db.WithContext(ctx).
		Joins("JOIN chat_participants cp ON cp.chat_id = chats.id").
		Where("cp.user_id = ?", userID).
		Where("LOWER(chats.title) LIKE LOWER(?)", like).
		Order("chats.updated_at DESC").
		Limit(limit).Find(&chats).Error
	return chats, err
}

func (r *ChatRepository) Participants(ctx context.Context, chatID string) ([]string, error) {
	var ids []string
	err := r.db.WithContext(ctx).
		Model(&domain.ChatParticipant{}).
		Where("chat_id = ?", chatID).
		Pluck("user_id", &ids).Error
	return ids, err
}

func (r *ChatRepository) IsParticipant(ctx context.Context, chatID, userID string) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Model(&domain.ChatParticipant{}).
		Where("chat_id = ? AND user_id = ?", chatID, userID).
		Count(&count).Error
	return count > 0, err
}

// GetParticipant возвращает запись участника чата.
func (r *ChatRepository) GetParticipant(ctx context.Context, chatID, userID string) (*domain.ChatParticipant, error) {
	var cp domain.ChatParticipant
	err := r.db.WithContext(ctx).Where("chat_id = ? AND user_id = ?", chatID, userID).First(&cp).Error
	if err != nil {
		return nil, err
	}
	return &cp, nil
}

// IsAdmin reports whether the user is an admin or owner of the chat.
func (r *ChatRepository) IsAdmin(ctx context.Context, chatID, userID string) (bool, error) {
	cp, err := r.GetParticipant(ctx, chatID, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	return cp.Role == string(domain.RoleAdmin) || cp.Role == string(domain.RoleOwner), nil
}

// IsOwner reports whether the user is the owner of the chat.
func (r *ChatRepository) IsOwner(ctx context.Context, chatID, userID string) (bool, error) {
	cp, err := r.GetParticipant(ctx, chatID, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	return cp.Role == string(domain.RoleOwner), nil
}

// SetRole changes the role of a participant.
func (r *ChatRepository) SetRole(ctx context.Context, chatID, userID, role string) error {
	return r.db.WithContext(ctx).Model(&domain.ChatParticipant{}).
		Where("chat_id = ? AND user_id = ?", chatID, userID).
		Update("role", role).Error
}

// RemoveParticipant deletes a participant from the chat.
func (r *ChatRepository) RemoveParticipant(ctx context.Context, chatID, userID string) error {
	return r.db.WithContext(ctx).Where("chat_id = ? AND user_id = ?", chatID, userID).
		Delete(&domain.ChatParticipant{}).Error
}

// UpdateChat saves title/avatar/description changes.
func (r *ChatRepository) UpdateChat(ctx context.Context, chat *domain.Chat) error {
	return r.db.WithContext(ctx).Model(chat).Updates(map[string]interface{}{
		"title":       chat.Title,
		"avatar_url":  chat.AvatarURL,
		"description": chat.Description,
		"updated_at":  time.Now(),
	}).Error
}

// SetEncryption changes the encryption mode of a chat (e.g. enable E2EE).
func (r *ChatRepository) SetEncryption(ctx context.Context, chatID, encryption string) error {
	return r.db.WithContext(ctx).Model(&domain.Chat{}).
		Where("id = ?", chatID).Update("encryption", encryption).Error
}

func (r *ChatRepository) AddParticipant(ctx context.Context, chatID, userID string) error {
	cp := domain.ChatParticipant{ChatID: chatID, UserID: userID, Role: "member", JoinedAt: time.Now()}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&cp).Error
}

// ParticipantsDetailed returns participant rows for a chat (earliest first).
func (r *ChatRepository) ParticipantsDetailed(ctx context.Context, chatID string) ([]domain.ChatParticipant, error) {
	var list []domain.ChatParticipant
	err := r.db.WithContext(ctx).
		Where("chat_id = ?", chatID).
		Order("joined_at ASC").
		Find(&list).Error
	return list, err
}

// SetPinned sets the per-user pinned flag for a chat.
func (r *ChatRepository) SetPinned(ctx context.Context, chatID, userID string, pinned bool) error {
	res := r.db.WithContext(ctx).Model(&domain.ChatParticipant{}).
		Where("chat_id = ? AND user_id = ?", chatID, userID).
		Update("pinned", pinned)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotParticipant
	}
	return nil
}

// SetArchived sets the per-user archived flag for a chat.
func (r *ChatRepository) SetArchived(ctx context.Context, chatID, userID string, archived bool) error {
	res := r.db.WithContext(ctx).Model(&domain.ChatParticipant{}).
		Where("chat_id = ? AND user_id = ?", chatID, userID).
		Update("archived", archived)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotParticipant
	}
	return nil
}

// TransferOwnership makes newOwner the chat owner and demotes the previous owner.
func (r *ChatRepository) TransferOwnership(ctx context.Context, chatID, newOwner string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&domain.ChatParticipant{}).
			Where("chat_id = ? AND role = ?", chatID, domain.RoleOwner).
			Update("role", domain.RoleAdmin).Error; err != nil {
			return err
		}
		res := tx.Model(&domain.ChatParticipant{}).
			Where("chat_id = ? AND user_id = ?", chatID, newOwner).
			Update("role", domain.RoleOwner)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotParticipant
		}
		return nil
	})
}

// NextOwnerCandidate returns the preferred next owner (admin first, then earliest joined).
func (r *ChatRepository) NextOwnerCandidate(ctx context.Context, chatID, excludeUserID string) (string, error) {
	var cp domain.ChatParticipant
	err := r.db.WithContext(ctx).
		Where("chat_id = ? AND user_id <> ?", chatID, excludeUserID).
		Order("CASE WHEN role = 'admin' THEN 0 ELSE 1 END, joined_at ASC").
		First(&cp).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", ErrNotParticipant
	}
	if err != nil {
		return "", err
	}
	return cp.UserID, nil
}

// SetInviteCode persists the invite code for a chat.
func (r *ChatRepository) SetInviteCode(ctx context.Context, chatID, code string) error {
	return r.db.WithContext(ctx).Model(&domain.Chat{}).
		Where("id = ?", chatID).Update("invite_code", code).Error
}

// FindByInviteCode returns a chat by invite code.
func (r *ChatRepository) FindByInviteCode(ctx context.Context, code string) (*domain.Chat, error) {
	var chat domain.Chat
	err := r.db.WithContext(ctx).Where("invite_code = ?", code).First(&chat).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrChatNotFound
	}
	if err != nil {
		return nil, err
	}
	return &chat, nil
}

// FindByUsername возвращает публичный канал по @username (без учёта регистра).
func (r *ChatRepository) FindByUsername(ctx context.Context, username string) (*domain.Chat, error) {
	var chat domain.Chat
	err := r.db.WithContext(ctx).
		Where("type = ? AND LOWER(username) = LOWER(?)", domain.ChatTypeChannel, strings.TrimSpace(username)).
		First(&chat).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrChatNotFound
	}
	if err != nil {
		return nil, err
	}
	return &chat, nil
}

// SetUsername сохраняет публичный username канала.
func (r *ChatRepository) SetUsername(ctx context.Context, chatID, username string) error {
	return r.db.WithContext(ctx).Model(&domain.Chat{}).
		Where("id = ?", chatID).Updates(map[string]interface{}{"username": username, "updated_at": time.Now()}).Error
}

// SetDefaultTTL сохраняет TTL исчезающих сообщений по умолчанию для чата.
func (r *ChatRepository) SetDefaultTTL(ctx context.Context, chatID string, ttlSeconds int) error {
	return r.db.WithContext(ctx).Model(&domain.Chat{}).
		Where("id = ?", chatID).Updates(map[string]interface{}{"default_ttl_seconds": ttlSeconds, "updated_at": time.Now()}).Error
}

// SearchChannels ищет публичные каналы по названию или username.
func (r *ChatRepository) SearchChannels(ctx context.Context, query string, limit int) ([]domain.Chat, error) {
	var chats []domain.Chat
	like := "%" + strings.ToLower(strings.TrimSpace(query)) + "%"
	err := r.db.WithContext(ctx).
		Where("type = ?", domain.ChatTypeChannel).
		Where("LOWER(title) LIKE ? OR LOWER(username) LIKE ?", like, like).
		Order("updated_at DESC").Limit(limit).Find(&chats).Error
	return chats, err
}

// SubscriberCount возвращает число подписчиков чата/канала.
func (r *ChatRepository) SubscriberCount(ctx context.Context, chatID string) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&domain.ChatParticipant{}).Where("chat_id = ?", chatID).Count(&count).Error
	return count, err
}

// CoParticipantIDs returns ids of users sharing at least one chat with userID.
func (r *ChatRepository) CoParticipantIDs(ctx context.Context, userID string) ([]string, error) {
	var ids []string
	err := r.db.WithContext(ctx).
		Model(&domain.ChatParticipant{}).
		Where("user_id <> ? AND chat_id IN (?)", userID,
			r.db.Model(&domain.ChatParticipant{}).Select("chat_id").Where("user_id = ?", userID)).
		Distinct("user_id").
		Pluck("user_id", &ids).Error
	return ids, err
}

// SetMuted toggles the mute flag for a participant (silences push/notifications).
func (r *ChatRepository) SetMuted(ctx context.Context, chatID, userID string, muted bool) error {
	return r.db.WithContext(ctx).Model(&domain.ChatParticipant{}).
		Where("chat_id = ? AND user_id = ?", chatID, userID).
		Update("muted", muted).Error
}

func (r *ChatRepository) Touch(ctx context.Context, chatID string) error {
	return r.db.WithContext(ctx).Model(&domain.Chat{}).Where("id = ?", chatID).
		Update("updated_at", time.Now()).Error
}

// RemoveUserEverywhere удаляет пользователя из всех чатов (при удалении аккаунта).
func (r *ChatRepository) RemoveUserEverywhere(ctx context.Context, userID string) error {
	return r.db.WithContext(ctx).Where("user_id = ?", userID).Delete(&domain.ChatParticipant{}).Error
}
