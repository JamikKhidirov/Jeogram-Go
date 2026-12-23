package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jeogram/messenger/internal/modules/bot/domain"
	"github.com/jeogram/messenger/internal/pkg/ids"
	"gorm.io/gorm"
)

// ErrBotNotFound indicates a missing bot.
var ErrBotNotFound = errors.New("bot not found")

// BotRepository persists bot records.
type BotRepository struct {
	db *gorm.DB
}

func NewBotRepository(db *gorm.DB) *BotRepository { return &BotRepository{db: db} }

func (r *BotRepository) Create(ctx context.Context, b *domain.Bot) error {
	if b.ID == "" {
		b.ID = uuid.NewString()
	}
	now := time.Now()
	if b.CreatedAt.IsZero() {
		b.CreatedAt = now
	}
	b.UpdatedAt = now
	if b.TokenVersion == 0 {
		b.TokenVersion = 1
	}
	return r.db.WithContext(ctx).Create(b).Error
}

func (r *BotRepository) Get(ctx context.Context, id string) (*domain.Bot, error) {
	if !ids.Valid(id) {
		return nil, ErrBotNotFound
	}
	var b domain.Bot
	if err := r.db.WithContext(ctx).Where("id = ?", id).First(&b).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrBotNotFound
		}
		return nil, err
	}
	return &b, nil
}

func (r *BotRepository) GetByUserID(ctx context.Context, userID string) (*domain.Bot, error) {
	var b domain.Bot
	if err := r.db.WithContext(ctx).Where("user_id = ?", userID).First(&b).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrBotNotFound
		}
		return nil, err
	}
	return &b, nil
}

func (r *BotRepository) ListByOwner(ctx context.Context, ownerID string) ([]domain.Bot, error) {
	var bots []domain.Bot
	err := r.db.WithContext(ctx).Where("owner_id = ?", ownerID).Order("created_at DESC").Find(&bots).Error
	return bots, err
}

func (r *BotRepository) Update(ctx context.Context, b *domain.Bot) error {
	b.UpdatedAt = time.Now()
	return r.db.WithContext(ctx).Save(b).Error
}

func (r *BotRepository) Delete(ctx context.Context, id string) error {
	return r.db.WithContext(ctx).Where("id = ?", id).Delete(&domain.Bot{}).Error
}

// IncrementTokenVersion увеличивает версию токена (старые токены становятся недействительны).
func (r *BotRepository) IncrementTokenVersion(ctx context.Context, id string) (int, error) {
	b, err := r.Get(ctx, id)
	if err != nil {
		return 0, err
	}
	b.TokenVersion++
	if err := r.Update(ctx, b); err != nil {
		return 0, err
	}
	return b.TokenVersion, nil
}

// FindActiveByUserIDs возвращает активных ботов для указанных user_id.
func (r *BotRepository) FindActiveByUserIDs(ctx context.Context, userIDs []string) ([]domain.Bot, error) {
	var bots []domain.Bot
	if len(userIDs) == 0 {
		return bots, nil
	}
	err := r.db.WithContext(ctx).Where("user_id IN ? AND active = ?", userIDs, true).Find(&bots).Error
	return bots, err
}
