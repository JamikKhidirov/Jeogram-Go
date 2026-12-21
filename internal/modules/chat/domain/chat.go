package domain

import "time"

// ChatType distinguishes one-on-one and group conversations.
type ChatType string

const (
	ChatTypePrivate ChatType = "private"
	ChatTypeGroup   ChatType = "group"
	ChatTypeChannel ChatType = "channel"
)

// Роли участников чата.
const (
	RoleOwner  string = "owner"
	RoleAdmin  string = "admin"
	RoleMember string = "member"
)

// Encryption modes for a chat.
const (
	// EncNone means messages are stored in plaintext on the server.
	EncNone string = "none"
	// EncE2EE means messages are end-to-end encrypted; the server only stores
	// opaque ciphertext and never sees the plaintext.
	EncE2EE string = "e2ee"
)

// Chat is a conversation container.
type Chat struct {
	ID                string    `gorm:"type:uuid;primary_key" json:"id"`
	Type              ChatType  `gorm:"size:16;not null" json:"type"`
	Title             string    `gorm:"size:128" json:"title,omitempty"`
	AvatarURL         string    `gorm:"size:512" json:"avatar_url,omitempty"`
	Description       string    `gorm:"type:text" json:"description,omitempty"`
	InviteCode        string    `gorm:"size:32;index" json:"invite_code,omitempty"`
	Username          string    `gorm:"size:64;index" json:"username,omitempty"`
	DefaultTTLSeconds int       `gorm:"default:0" json:"default_ttl_seconds,omitempty"`
	Encryption        string    `gorm:"size:16;not null;default:'none'" json:"encryption"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

func (Chat) TableName() string { return "chats" }

// ChatParticipant links users to chats.
type ChatParticipant struct {
	ChatID   string    `gorm:"type:uuid;primaryKey" json:"chat_id"`
	UserID   string    `gorm:"type:uuid;primaryKey;index:idx_cp_user_id" json:"user_id"`
	Role     string    `gorm:"size:16;default:'member'" json:"role"`
	Muted    bool      `gorm:"not null;default:false" json:"muted"`
	Pinned   bool      `gorm:"not null;default:false" json:"pinned"`
	Archived bool      `gorm:"not null;default:false" json:"archived"`
	JoinedAt time.Time `json:"joined_at"`
}

func (ChatParticipant) TableName() string { return "chat_participants" }

// LastMessage is the short preview of the latest chat message.
type LastMessage struct {
	ID        string `json:"id"`
	SenderID  string `json:"sender_id"`
	Type      string `json:"type"`
	Text      string `json:"text,omitempty"`
	MediaURL  string `json:"media_url,omitempty"`
	Status    string `json:"status,omitempty"`
	CreatedAt string `json:"created_at"`
}

// ChatMember is a detailed participant projection with profile fields.
type ChatMember struct {
	UserID      string `json:"user_id"`
	Username    string `json:"username,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
	AvatarURL   string `json:"avatar_url,omitempty"`
	Role        string `json:"role"`
	JoinedAt    string `json:"joined_at"`
}

// PublicChat is the safe projection of a Chat.
type PublicChat struct {
	ID                string       `json:"id"`
	Type              ChatType     `json:"type"`
	Title             string       `json:"title,omitempty"`
	AvatarURL         string       `json:"avatar_url,omitempty"`
	Description       string       `json:"description,omitempty"`
	InviteCode        string       `json:"invite_code,omitempty"`
	Username          string       `json:"username,omitempty"`
	DefaultTTLSeconds int          `json:"default_ttl_seconds,omitempty"`
	Subscribers       int64        `json:"subscribers,omitempty"`
	Encryption        string       `json:"encryption"`
	Participants      []string     `json:"participants,omitempty"`
	Members           []ChatMember `json:"members,omitempty"`
	Pinned            bool         `json:"pinned"`
	Archived          bool         `json:"archived"`
	Muted             bool         `json:"muted"`
	UnreadCount       int64        `json:"unread_count"`
	LastMessage       *LastMessage `json:"last_message"`
	CreatedAt         string       `json:"created_at"`
}

// CreatePrivateChatRequest creates a 1:1 conversation with another user.
type CreatePrivateChatRequest struct {
	UserID string `json:"user_id" validate:"required"`
}

// CreateGroupChatRequest creates a group conversation.
type CreateGroupChatRequest struct {
	Title          string   `json:"title" validate:"required,max=128"`
	Description    string   `json:"description" validate:"omitempty,max=500"`
	ParticipantIDs []string `json:"participant_ids" validate:"required,min=1,dive,required"`
	AvatarURL      string   `json:"avatar_url" validate:"omitempty,url,max=512"`
}

// CreateChannelRequest создаёт публичный канал.
type CreateChannelRequest struct {
	Title             string `json:"title" validate:"required,max=128"`
	Username          string `json:"username,omitempty" validate:"omitempty,max=32"`
	Description       string `json:"description,omitempty" validate:"omitempty,max=1000"`
	DefaultTTLSeconds int    `json:"default_ttl_seconds,omitempty"`
}

// SetChannelUsernameRequest меняет публичный @username канала.
type SetChannelUsernameRequest struct {
	Username string `json:"username" validate:"required"`
}

// SetChannelSettingsRequest меняет настройки канала (TTL по умолчанию).
type SetChannelSettingsRequest struct {
	DefaultTTLSeconds *int `json:"default_ttl_seconds"`
}

// JoinChatRequest joins a group chat by invite code.
type JoinChatRequest struct {
	InviteCode string `json:"invite_code" validate:"required"`
}
