package domain

import "time"

// PollOption — вариант ответа в опросе.
type PollOption struct {
	Text string `json:"text"`
}

// Poll — опрос, прикреплённый к сообщению типа poll.
type Poll struct {
	ID        string       `gorm:"type:uuid;primary_key" json:"id"`
	MessageID string       `gorm:"type:uuid;index" json:"message_id"`
	ChatID    string       `gorm:"type:uuid;index" json:"chat_id"`
	CreatorID string       `gorm:"type:uuid" json:"creator_id"`
	Question  string       `gorm:"type:text;not null" json:"question"`
	Options   []PollOption `gorm:"type:jsonb;serializer:json" json:"options"`
	Multiple  bool         `json:"multiple"`
	Anonymous bool         `json:"anonymous"`
	ClosesAt  *time.Time   `json:"closes_at,omitempty"`
	ClosedAt  *time.Time   `json:"closed_at,omitempty"`
	CreatedAt time.Time    `json:"created_at"`
}

func (Poll) TableName() string { return "polls" }

// PollVote — голос пользователя за вариант опроса.
type PollVote struct {
	PollID      string    `gorm:"type:uuid;primaryKey" json:"poll_id"`
	UserID      string    `gorm:"type:uuid;primaryKey" json:"user_id"`
	OptionIndex int       `gorm:"primaryKey" json:"option_index"`
	CreatedAt   time.Time `json:"created_at"`
}

func (PollVote) TableName() string { return "poll_votes" }

// CreatePollRequest — тело запроса POST /polls.
type CreatePollRequest struct {
	ChatID    string   `json:"chat_id" validate:"required"`
	Question  string   `json:"question" validate:"required"`
	Options   []string `json:"options" validate:"required,min=2,max=10"`
	Multiple  bool     `json:"multiple"`
	Anonymous bool     `json:"anonymous"`
	ClosesAt  string   `json:"closes_at,omitempty"`
}

// VotePollRequest — тело запроса POST /polls/{id}/vote.
type VotePollRequest struct {
	OptionIndex int `json:"option_index"`
}

// PollOptionResult — вариант опроса с числом голосов.
type PollOptionResult struct {
	Index int    `json:"index"`
	Text  string `json:"text"`
	Votes int    `json:"votes"`
}

// PollResult — публичное представление опроса с результатами.
type PollResult struct {
	ID         string             `json:"id"`
	MessageID  string             `json:"message_id"`
	ChatID     string             `json:"chat_id"`
	CreatorID  string             `json:"creator_id"`
	Question   string             `json:"question"`
	Options    []PollOptionResult `json:"options"`
	Multiple   bool               `json:"multiple"`
	Anonymous  bool               `json:"anonymous"`
	TotalVotes int                `json:"total_votes"`
	VotedByMe  []int              `json:"voted_by_me,omitempty"`
	Closed     bool               `json:"closed"`
	ClosesAt   *string            `json:"closes_at,omitempty"`
	CreatedAt  string             `json:"created_at"`
}
