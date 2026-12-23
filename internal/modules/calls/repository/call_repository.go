package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jeogram/messenger/internal/modules/calls/domain"
	"github.com/jeogram/messenger/internal/pkg/ids"
	"gorm.io/gorm"
)

// ErrCallNotFound indicates a missing call.
var ErrCallNotFound = errors.New("call not found")

// CallRepository persists call records.
type CallRepository struct {
	db *gorm.DB
}

func NewCallRepository(db *gorm.DB) *CallRepository {
	return &CallRepository{db: db}
}

func (r *CallRepository) Create(ctx context.Context, c *domain.Call) error {
	c.ID = uuid.NewString()
	c.StartedAt = time.Now()
	c.Status = domain.CallStatusActive
	return r.db.WithContext(ctx).Create(c).Error
}

func (r *CallRepository) End(ctx context.Context, id string) error {
	return r.Finish(ctx, id, domain.CallStatusEnded, "", "")
}

// Finish persists terminal call state (status, ended_at, ended_by, reason).
func (r *CallRepository) Finish(ctx context.Context, id string, status domain.CallStatus, endedBy, reason string) error {
	now := time.Now()
	res := r.db.WithContext(ctx).Model(&domain.Call{}).Where("id = ?", id).Updates(map[string]interface{}{
		"status":     status,
		"ended_at":   now,
		"ended_by":   endedBy,
		"end_reason": reason,
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrCallNotFound
	}
	return nil
}

// Get returns a single call record.
func (r *CallRepository) Get(ctx context.Context, id string) (*domain.Call, error) {
	if !ids.Valid(id) {
		return nil, ErrCallNotFound
	}
	var c domain.Call
	if err := r.db.WithContext(ctx).Where("id = ?", id).First(&c).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCallNotFound
		}
		return nil, err
	}
	return &c, nil
}

// Update persists changes to a call record.
func (r *CallRepository) Update(ctx context.Context, c *domain.Call) error {
	return r.db.WithContext(ctx).Save(c).Error
}

// ListByUser возвращает историю звонков пользователя (инициатор или участник чата).
func (r *CallRepository) ListByUser(ctx context.Context, userID string, limit, offset int) ([]domain.Call, error) {
	var calls []domain.Call
	err := r.db.WithContext(ctx).
		Joins("JOIN chat_participants cp ON cp.chat_id = calls.chat_id").
		Where("cp.user_id = ?", userID).
		Order("calls.started_at DESC").
		Limit(limit).Offset(offset).
		Find(&calls).Error
	return calls, err
}

// ListActive возвращает все активные (незавершённые) звонки.
func (r *CallRepository) ListActive(ctx context.Context) ([]domain.Call, error) {
	var calls []domain.Call
	err := r.db.WithContext(ctx).
		Where("status = ?", domain.CallStatusActive).
		Order("calls.started_at DESC").
		Find(&calls).Error
	return calls, err
}

// ListActiveByUser returns active calls visible to the user (their chats).
func (r *CallRepository) ListActiveByUser(ctx context.Context, userID string) ([]domain.Call, error) {
	var calls []domain.Call
	err := r.db.WithContext(ctx).
		Joins("JOIN chat_participants cp ON cp.chat_id = calls.chat_id").
		Where("cp.user_id = ? AND calls.status = ?", userID, domain.CallStatusActive).
		Order("calls.started_at DESC").
		Distinct("calls.*").
		Find(&calls).Error
	return calls, err
}

// ListActiveBefore returns active calls started before the given time.
func (r *CallRepository) ListActiveBefore(ctx context.Context, before time.Time) ([]domain.Call, error) {
	var calls []domain.Call
	err := r.db.WithContext(ctx).
		Where("status = ? AND started_at < ?", domain.CallStatusActive, before).
		Order("calls.started_at ASC").
		Find(&calls).Error
	return calls, err
}
