package repository

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jeogram/messenger/internal/modules/auth/domain"
	"github.com/jeogram/messenger/internal/pkg/ids"
	"gorm.io/gorm"
)

// ErrUserNotFound is returned when a user cannot be located.
var ErrUserNotFound = errors.New("user not found")

// ErrDuplicateEmail / ErrDuplicateUsername indicate a uniqueness violation.
var ErrDuplicateEmail = errors.New("email already in use")
var ErrDuplicateUsername = errors.New("username already in use")

// ErrDuplicateBoth indicates that both email and username are already taken.
var ErrDuplicateBoth = errors.New("email and username already in use")

// ErrDuplicate indicates an unspecified uniqueness violation.
var ErrDuplicate = errors.New("email or username already in use")

// UserRepository persists and loads users.
type UserRepository struct {
	db *gorm.DB
}

func NewUserRepository(db *gorm.DB) *UserRepository {
	return &UserRepository{db: db}
}

func (r *UserRepository) Create(ctx context.Context, u *domain.User) error {
	u.ID = uuid.NewString()
	if err := r.db.WithContext(ctx).Create(u).Error; err != nil {
		if dup := duplicateFieldError(err); dup != nil {
			return dup
		}
		return err
	}
	return nil
}

func (r *UserRepository) GetByEmail(ctx context.Context, email string) (*domain.User, error) {
	var u domain.User
	err := r.db.WithContext(ctx).Where("LOWER(email) = ?", strings.ToLower(strings.TrimSpace(email))).First(&u).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (r *UserRepository) GetByID(ctx context.Context, id string) (*domain.User, error) {
	if !ids.Valid(id) {
		return nil, ErrUserNotFound
	}
	var u domain.User
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&u).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (r *UserRepository) GetByUsername(ctx context.Context, username string) (*domain.User, error) {
	var u domain.User
	err := r.db.WithContext(ctx).Where("LOWER(username) = ?", strings.ToLower(strings.TrimSpace(username))).First(&u).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// GetByPhone возвращает пользователя по номеру телефона (если указан).
func (r *UserRepository) GetByPhone(ctx context.Context, phone string) (*domain.User, error) {
	var u domain.User
	err := r.db.WithContext(ctx).Where("phone = ?", phone).First(&u).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (r *UserRepository) Update(ctx context.Context, u *domain.User) error {
	if err := r.db.WithContext(ctx).Save(u).Error; err != nil {
		if dup := duplicateFieldError(err); dup != nil {
			return dup
		}
		return err
	}
	return nil
}

// SetLastSeen persists the last time the user was seen online.
func (r *UserRepository) SetLastSeen(ctx context.Context, id string, at time.Time) error {
	return r.db.WithContext(ctx).Model(&domain.User{}).
		Where("id = ?", id).
		UpdateColumn("last_seen_at", at).Error
}

// GetByIDs returns users matching the given ids (missing ids are skipped).
func (r *UserRepository) GetByIDs(ctx context.Context, ids []string) ([]domain.User, error) {
	var users []domain.User
	if len(ids) == 0 {
		return users, nil
	}
	err := r.db.WithContext(ctx).Where("id IN ?", ids).Find(&users).Error
	return users, err
}

// Delete удаляет пользователя по id.
func (r *UserRepository) Delete(ctx context.Context, id string) error {
	return r.db.WithContext(ctx).Where("id = ?", id).Delete(&domain.User{}).Error
}

func (r *UserRepository) Search(ctx context.Context, query string, limit int) ([]domain.User, error) {
	var users []domain.User
	like := "%" + query + "%"
	// LOWER(...) LIKE LOWER(...) работает и в PostgreSQL, и в SQLite.
	err := r.db.WithContext(ctx).
		Where("LOWER(username) LIKE LOWER(?) OR LOWER(display_name) LIKE LOWER(?)", like, like).
		Limit(limit).Find(&users).Error
	return users, err
}

func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "duplicate key value") ||
		strings.Contains(msg, "unique constraint failed") ||
		strings.Contains(msg, "unique violation") ||
		strings.Contains(msg, "constraint failed: unique")
}

// duplicateFieldError maps driver unique-violation errors (PostgreSQL and SQLite)
// to the corresponding repository sentinel error.
func duplicateFieldError(err error) error {
	if !isUniqueViolation(err) {
		return nil
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "email") && strings.Contains(msg, "username"):
		return ErrDuplicateBoth
	case strings.Contains(msg, "email"):
		return ErrDuplicateEmail
	case strings.Contains(msg, "username"):
		return ErrDuplicateUsername
	default:
		return ErrDuplicate
	}
}
