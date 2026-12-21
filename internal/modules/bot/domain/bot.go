package domain

import "time"

// Bot — учётная запись бота, привязанная к пользователю (users.role = 'bot').
type Bot struct {
	ID            string    `gorm:"type:uuid;primaryKey" json:"id"`
	UserID        string    `gorm:"type:uuid;uniqueIndex" json:"user_id"`
	OwnerID       string    `gorm:"type:uuid;index" json:"owner_id"`
	Name          string    `gorm:"size:128;not null" json:"name"`
	Username      string    `gorm:"size:64;uniqueIndex;not null" json:"username"`
	Description   string    `gorm:"type:text" json:"description,omitempty"`
	WebhookURL    string    `gorm:"size:512" json:"webhook_url,omitempty"`
	WebhookSecret string    `gorm:"size:128" json:"-"`
	TokenVersion  int       `gorm:"default:1" json:"token_version"`
	Active        bool      `gorm:"default:true" json:"active"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func (Bot) TableName() string { return "bots" }

// PublicBot — публичное представление бота (без секретов).
type PublicBot struct {
	ID           string `json:"id"`
	UserID       string `json:"user_id"`
	OwnerID      string `json:"owner_id"`
	Name         string `json:"name"`
	Username     string `json:"username"`
	Description  string `json:"description,omitempty"`
	WebhookURL   string `json:"webhook_url,omitempty"`
	Active       bool   `json:"active"`
	TokenVersion int    `json:"token_version"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

// BotWithToken — ответ при создании/ротации токена: бот + access-токен.
type BotWithToken struct {
	PublicBot
	Token string `json:"token"`
}

// CreateBotRequest — тело запроса POST /bots.
type CreateBotRequest struct {
	Name        string `json:"name" validate:"required,max=128"`
	Username    string `json:"username" validate:"required,min=4,max=32"`
	Description string `json:"description,omitempty" validate:"omitempty,max=1000"`
	WebhookURL  string `json:"webhook_url,omitempty" validate:"omitempty,url"`
}

// UpdateBotRequest — тело запроса PUT /bots/{id}.
type UpdateBotRequest struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	WebhookURL  *string `json:"webhook_url,omitempty"`
	Active      *bool   `json:"active,omitempty"`
}

// ToPublic преобразует модель в публичное представление.
func (b *Bot) ToPublic() PublicBot {
	return PublicBot{
		ID:           b.ID,
		UserID:       b.UserID,
		OwnerID:      b.OwnerID,
		Name:         b.Name,
		Username:     b.Username,
		Description:  b.Description,
		WebhookURL:   b.WebhookURL,
		Active:       b.Active,
		TokenVersion: b.TokenVersion,
		CreatedAt:    b.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:    b.UpdatedAt.UTC().Format(time.RFC3339),
	}
}
