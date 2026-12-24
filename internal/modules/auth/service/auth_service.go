package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/jeogram/messenger/internal/config"
	"github.com/jeogram/messenger/internal/modules/auth/domain"
	"github.com/jeogram/messenger/internal/modules/auth/repository"
	notifdomain "github.com/jeogram/messenger/internal/modules/notification/domain"
	notificationrepo "github.com/jeogram/messenger/internal/modules/notification/repository"
	"github.com/jeogram/messenger/internal/pkg/auth"
	"github.com/jeogram/messenger/internal/pkg/cache"
	"github.com/jeogram/messenger/internal/pkg/mail"
	"github.com/jeogram/messenger/internal/pkg/realtime"
	"github.com/jeogram/messenger/internal/pkg/webhook"
	"github.com/jeogram/messenger/internal/pkg/ws"
	"github.com/pquerna/otp/totp"
	"github.com/rs/zerolog/log"
)

// ErrInvalidCredentials is returned when login fails.
var ErrInvalidCredentials = errors.New("invalid credentials")

// ErrEmailNotVerified is returned when email verification is required.
var ErrEmailNotVerified = errors.New("email not verified")

// AuthService implements authentication use cases.
type AuthService struct {
	repo     *repository.UserRepository
	vrfRepo  *repository.VerificationRepository
	jwt      *auth.JWT
	cache    *cache.Redis
	mailer   *mail.Mailer
	authCfg  config.AuthConfig
	webhooks *webhook.Dispatcher
	devices  *notificationrepo.DeviceRepository
	hub      realtime.Broadcaster
	// localeProvider возвращает язык интерфейса пользователя (ru/en) для писем.
	localeProvider func(ctx context.Context, userID string) string
	// publicBaseURL — канонический внешний адрес сервиса для ссылок в письмах.
	publicBaseURL string
}

func NewAuthService(repo *repository.UserRepository, vrfRepo *repository.VerificationRepository, jwt *auth.JWT, c *cache.Redis, mailer *mail.Mailer, authCfg config.AuthConfig, webhooks *webhook.Dispatcher, devices *notificationrepo.DeviceRepository) *AuthService {
	return &AuthService{repo: repo, vrfRepo: vrfRepo, jwt: jwt, cache: c, mailer: mailer, authCfg: authCfg, webhooks: webhooks, devices: devices}
}

// SetBroadcaster подключает realtime-канал для события auth.code_sent.
func (s *AuthService) SetBroadcaster(hub realtime.Broadcaster) { s.hub = hub }

// SetLocaleProvider задаёт функцию, возвращающую язык пользователя (ru/en).
func (s *AuthService) SetLocaleProvider(fn func(ctx context.Context, userID string) string) {
	s.localeProvider = fn
}

// SetPublicBaseURL задаёт внешний адрес сервиса для ссылок подтверждения.
func (s *AuthService) SetPublicBaseURL(base string) {
	s.publicBaseURL = strings.TrimRight(strings.TrimSpace(base), "/")
}

func (s *AuthService) localeFor(ctx context.Context, userID string) string {
	if s.localeProvider == nil {
		return "ru"
	}
	return mail.NormalizeLocale(s.localeProvider(ctx, userID))
}

func (s *AuthService) verifyURLFor(token string, purpose domain.VerificationPurpose) string {
	if token == "" || purpose != domain.PurposeEmailVerify || s.publicBaseURL == "" {
		return ""
	}
	return s.publicBaseURL + "/auth/verify-email/confirm?token=" + token
}

func (s *AuthService) sendCodeEmail(ctx context.Context, userID, target, code string, purpose domain.VerificationPurpose, token string) error {
	if s.mailer == nil {
		return nil
	}
	return s.mailer.SendCodeLocalized(ctx, target, code, string(purpose), s.localeFor(ctx, userID), s.verifyURLFor(token, purpose))
}

// notifyCodeSent сообщает клиенту, что код подтверждения отправлен.
func (s *AuthService) notifyCodeSent(userID, target, purpose string) {
	if s.hub == nil || userID == "" {
		return
	}
	s.hub.SendToUsers([]string{userID}, ws.Outbound{
		Type: "auth.code_sent",
		Payload: map[string]interface{}{
			"email":   target,
			"purpose": purpose,
		},
	})
}

// generateCode возвращает случайный числовой код заданной длины.
func generateCode(length int) string {
	if length <= 0 {
		length = 6
	}
	const digits = "0123456789"
	b := make([]byte, length)
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(digits))))
		if err != nil {
			b[i] = digits[time.Now().UnixNano()%int64(len(digits))]
			continue
		}
		b[i] = digits[n.Int64()]
	}
	return string(b)
}

// generateToken возвращает случайный hex-токен для ссылки подтверждения.
func generateToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// Register creates a new account, then sends an email verification code.
func (s *AuthService) Register(ctx context.Context, req domain.RegisterRequest) (*domain.AuthResult, error) {
	email := normalizeEmail(req.Email)
	username := strings.TrimSpace(req.Username)
	_, emailErr := s.repo.GetByEmail(ctx, email)
	emailTaken := emailErr == nil
	if emailErr != nil && !errors.Is(emailErr, repository.ErrUserNotFound) {
		return nil, emailErr
	}
	_, usernameErr := s.repo.GetByUsername(ctx, username)
	usernameTaken := usernameErr == nil
	if usernameErr != nil && !errors.Is(usernameErr, repository.ErrUserNotFound) {
		return nil, usernameErr
	}
	switch {
	case emailTaken && usernameTaken:
		return nil, repository.ErrDuplicateBoth
	case emailTaken:
		return nil, repository.ErrDuplicateEmail
	case usernameTaken:
		return nil, repository.ErrDuplicateUsername
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		return nil, err
	}
	u := &domain.User{
		Email:        email,
		Username:     username,
		Phone:        strings.TrimSpace(req.Phone),
		PasswordHash: hash,
		DisplayName:  username,
		Status:       domain.StatusActive,
		Role:         domain.RoleUser,
	}
	if err := s.repo.Create(ctx, u); err != nil {
		return nil, err
	}
	s.sendVerification(ctx, u, domain.PurposeEmailVerify)
	if s.webhooks != nil {
		s.webhooks.Send("user.registered", map[string]interface{}{
			"user_id":  u.ID,
			"email":    u.Email,
			"username": u.Username,
		})
	}
	return s.issue(ctx, u)
}

// Login authenticates a user by email + password.
// Если у пользователя включён 2FA, вместо токенов возвращается TwoFactorChallenge
// (two_factor_token), который нужно подтвердить через /auth/2fa/verify.
func (s *AuthService) Login(ctx context.Context, req domain.LoginRequest) (*domain.AuthResult, *domain.TwoFactorChallenge, error) {
	u, err := s.repo.GetByEmail(ctx, normalizeEmail(req.Email))
	if err != nil {
		if errors.Is(err, repository.ErrUserNotFound) {
			return nil, nil, ErrInvalidCredentials
		}
		return nil, nil, err
	}
	if !auth.CheckPassword(u.PasswordHash, req.Password) {
		return nil, nil, ErrInvalidCredentials
	}
	if u.Status == domain.StatusBanned {
		return nil, nil, errors.New("account banned")
	}
	if s.authCfg.RequireEmailVerified && !u.EmailVerified {
		return nil, nil, ErrEmailNotVerified
	}
	if u.TwoFactorEnabled && u.TOTPSecret != "" {
		token, err := s.jwt.Generate2FA(u.ID, u.Email)
		if err != nil {
			return nil, nil, err
		}
		return nil, &domain.TwoFactorChallenge{Required: true, Token: token}, nil
	}
	res, err := s.issue(ctx, u)
	return res, nil, err
}

// sendVerification генерирует и отправляет код подтверждения на email.
func (s *AuthService) sendVerification(ctx context.Context, u *domain.User, purpose domain.VerificationPurpose) {
	if u.Email == "" {
		return
	}
	code := generateCode(s.authCfg.OTPLength)
	token := ""
	if purpose == domain.PurposeEmailVerify {
		token = generateToken()
	}
	uid := u.ID
	vc := &domain.VerificationCode{
		UserID:    &uid,
		Target:    u.Email,
		Purpose:   purpose,
		Code:      code,
		Token:     token,
		ExpiresAt: time.Now().Add(s.authCfg.CodeTTL),
	}
	_ = s.vrfRepo.Create(ctx, vc)
	if err := s.sendCodeEmail(ctx, u.ID, u.Email, code, purpose, token); err != nil {
		log.Error().Err(err).Str("to", u.Email).Str("purpose", string(purpose)).
			Msg("не удалось отправить код подтверждения на email")
	}
	s.notifyCodeSent(u.ID, u.Email, string(purpose))
}

// VerifyEmail подтверждает email по коду из письма.
func (s *AuthService) VerifyEmail(ctx context.Context, userID, code string) error {
	u, err := s.repo.GetByID(ctx, userID)
	if err != nil {
		return err
	}
	vc, err := s.vrfRepo.FindValid(ctx, u.Email, domain.PurposeEmailVerify, code)
	if err != nil {
		return errors.New("invalid or expired code")
	}
	_ = s.vrfRepo.MarkUsed(ctx, vc.ID)
	u.EmailVerified = true
	return s.repo.Update(ctx, u)
}

// VerifyEmailByToken подтверждает email по ссылке из письма (без JWT).
// Возвращает подтверждённого пользователя для отображения результата.
func (s *AuthService) VerifyEmailByToken(ctx context.Context, token string) (*domain.User, error) {
	vc, err := s.vrfRepo.FindValidByToken(ctx, token, domain.PurposeEmailVerify)
	if err != nil {
		return nil, errors.New("invalid or expired link")
	}
	if vc.UserID == nil || *vc.UserID == "" {
		return nil, errors.New("invalid or expired link")
	}
	u, err := s.repo.GetByID(ctx, *vc.UserID)
	if err != nil {
		return nil, err
	}
	if !u.EmailVerified {
		u.EmailVerified = true
		if err := s.repo.Update(ctx, u); err != nil {
			return nil, err
		}
	}
	_ = s.vrfRepo.MarkUsed(ctx, vc.ID)
	return u, nil
}

// ResendVerification повторно отправляет код подтверждения email.
func (s *AuthService) ResendVerification(ctx context.Context, userID string) error {
	u, err := s.repo.GetByID(ctx, userID)
	if err != nil {
		return err
	}
	if u.EmailVerified {
		return errors.New("email already verified")
	}
	s.sendVerification(ctx, u, domain.PurposeEmailVerify)
	return nil
}

// RequestPhoneOTP генерирует и «отправляет» OTP на номер телефона.
// Если у пользователя с таким телефоном есть email — код уходит на email,
// иначе (dev-режим) код пишется в лог сервера.
func (s *AuthService) RequestPhoneOTP(ctx context.Context, phone string) error {
	phone = strings.TrimSpace(phone)
	if phone == "" {
		return errors.New("phone required")
	}
	u, err := s.repo.GetByPhone(ctx, phone)
	if err != nil && !errors.Is(err, repository.ErrUserNotFound) {
		return err
	}
	if errors.Is(err, repository.ErrUserNotFound) {
		u = nil
	}
	target := phone
	if u != nil && u.Email != "" {
		target = u.Email
	}
	code := generateCode(s.authCfg.OTPLength)
	vc := &domain.VerificationCode{
		UserID:    optionalUserID(u),
		Target:    target,
		Purpose:   domain.PurposePhoneOTP,
		Code:      code,
		ExpiresAt: time.Now().Add(s.authCfg.CodeTTL),
	}
	if err := s.vrfRepo.Create(ctx, vc); err != nil {
		return err
	}
	// Deliver the code to the user's email when we have one. For unknown
	// phone numbers we keep the endpoint enumeration-safe and skip email.
	if strings.Contains(target, "@") {
		if err := s.sendCodeEmail(ctx, uidOrEmpty(u), target, code, domain.PurposePhoneOTP, ""); err != nil {
			return err
		}
	}
	s.notifyCodeSent(uidOrEmpty(u), target, string(domain.PurposePhoneOTP))
	return nil
}

// LoginPhone выполняет вход по номеру телефона и OTP-коду.
func (s *AuthService) LoginPhone(ctx context.Context, phone, code string) (*domain.AuthResult, error) {
	phone = strings.TrimSpace(phone)
	u, err := s.repo.GetByPhone(ctx, phone)
	if err != nil {
		return nil, ErrInvalidCredentials
	}
	target := phone
	if u.Email != "" {
		target = u.Email
	}
	vc, err := s.vrfRepo.FindValid(ctx, target, domain.PurposePhoneOTP, code)
	if err != nil {
		return nil, errors.New("invalid or expired code")
	}
	_ = s.vrfRepo.MarkUsed(ctx, vc.ID)
	u.PhoneVerified = true
	_ = s.repo.Update(ctx, u)
	return s.issue(ctx, u)
}

func uidOrEmpty(u *domain.User) string {
	if u == nil {
		return ""
	}
	return u.ID
}

func optionalUserID(u *domain.User) *string {
	if u == nil || u.ID == "" {
		return nil
	}
	id := u.ID
	return &id
}

// --- Административные действия с пользователями ---

// SetStatus меняет статус аккаунта (active/banned/suspended).
func (s *AuthService) SetStatus(ctx context.Context, id, status string) error {
	u, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return err
	}
	u.Status = status
	return s.repo.Update(ctx, u)
}

// SetRole меняет роль пользователя (user/admin).
func (s *AuthService) SetRole(ctx context.Context, id, role string) error {
	u, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return err
	}
	u.Role = role
	return s.repo.Update(ctx, u)
}

// DeleteUser удаляет аккаунт по id (soft/native delete).
func (s *AuthService) DeleteUser(ctx context.Context, id string) error {
	return s.repo.Delete(ctx, id)
}

// SearchUsers ищет пользователей по username/display_name/email.
func (s *AuthService) SearchUsers(ctx context.Context, query string, limit int) ([]domain.User, error) {
	users, err := s.repo.Search(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	return users, nil
}

// ForgotPassword инициирует сброс пароля: отправляет код на email.
// Для защиты от перебора возвращает nil даже если email не существует.
func (s *AuthService) ForgotPassword(ctx context.Context, email string) error {
	u, err := s.repo.GetByEmail(ctx, normalizeEmail(email))
	if err != nil {
		return nil
	}
	code := generateCode(s.authCfg.OTPLength)
	uid := u.ID
	vc := &domain.VerificationCode{
		UserID:    &uid,
		Target:    u.Email,
		Purpose:   domain.PurposePasswordReset,
		Code:      code,
		ExpiresAt: time.Now().Add(s.authCfg.CodeTTL),
	}
	_ = s.vrfRepo.Create(ctx, vc)
	if err := s.sendCodeEmail(ctx, u.ID, u.Email, code, domain.PurposePasswordReset, ""); err != nil {
		log.Error().Err(err).Str("to", u.Email).Msg("не удалось отправить код сброса пароля")
	}
	return nil
}

// ResetPassword меняет пароль по email + коду из письма.
func (s *AuthService) ResetPassword(ctx context.Context, email, code, newPassword string) error {
	if len(newPassword) < 8 {
		return errors.New("password must be at least 8 characters")
	}
	u, err := s.repo.GetByEmail(ctx, normalizeEmail(email))
	if err != nil {
		return err
	}
	vc, err := s.vrfRepo.FindValid(ctx, u.Email, domain.PurposePasswordReset, code)
	if err != nil {
		return errors.New("invalid or expired code")
	}
	_ = s.vrfRepo.MarkUsed(ctx, vc.ID)
	hash, err := auth.HashPassword(newPassword)
	if err != nil {
		return err
	}
	u.PasswordHash = hash
	return s.repo.Update(ctx, u)
}

// Refresh exchanges a refresh token for a new token pair.
func (s *AuthService) Refresh(ctx context.Context, refreshToken string) (*domain.AuthResult, error) {
	claims, err := s.jwt.ParseRefresh(refreshToken)
	if err != nil {
		return nil, err
	}
	// Если Redis отключён, работаем в stateless-режиме (проверка отзыва пропускается).
	if s.cache != nil {
		stored, ok, err := s.cache.Get(ctx, refreshKey(claims.UserID))
		if err != nil {
			return nil, err
		}
		if !ok || stored != refreshToken {
			return nil, errors.New("refresh token revoked")
		}
	}
	u, err := s.repo.GetByID(ctx, claims.UserID)
	if err != nil {
		return nil, err
	}
	return s.issue(ctx, u)
}

// Logout revokes the refresh token.
func (s *AuthService) Logout(ctx context.Context, userID string) error {
	if s.cache == nil {
		return nil
	}
	return s.cache.Del(ctx, refreshKey(userID))
}

// LogoutAll выходит из всех устройств: отзывает refresh-токен и удаляет все
// регистрации устройств пользователя (эффективный удалённый выход везде).
func (s *AuthService) LogoutAll(ctx context.Context, userID string) error {
	if s.cache != nil {
		_ = s.cache.Del(ctx, refreshKey(userID))
	}
	if s.devices != nil {
		if err := s.devices.DeleteAll(ctx, userID); err != nil {
			return err
		}
	}
	return nil
}

// Sessions возвращает историю активных устройств/входов пользователя
// (платформа, модель, ОС, IP, время) — основа функции «история входов».
func (s *AuthService) Sessions(ctx context.Context, userID string) ([]notifdomain.DeviceToken, error) {
	if s.devices == nil {
		return []notifdomain.DeviceToken{}, nil
	}
	return s.devices.TokensForUser(ctx, userID)
}

// Me returns the current user profile.
func (s *AuthService) Me(ctx context.Context, userID string) (*domain.PublicUser, error) {
	u, err := s.repo.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	return domain.ToPublic(u), nil
}

// ChangePassword меняет пароль при известном старом пароле.
func (s *AuthService) ChangePassword(ctx context.Context, userID, oldPassword, newPassword string) error {
	if len(newPassword) < 8 {
		return errors.New("password must be at least 8 characters")
	}
	u, err := s.repo.GetByID(ctx, userID)
	if err != nil {
		return err
	}
	if !auth.CheckPassword(u.PasswordHash, oldPassword) {
		return errors.New("invalid current password")
	}
	hash, err := auth.HashPassword(newPassword)
	if err != nil {
		return err
	}
	u.PasswordHash = hash
	if err := s.repo.Update(ctx, u); err != nil {
		return err
	}
	// Завершаем все сессии после смены пароля.
	return s.LogoutAll(ctx, userID)
}

// RequestEmailChange отправляет код подтверждения на новый email
// (и уведомление о смене — на текущий).
func (s *AuthService) RequestEmailChange(ctx context.Context, userID, newEmail string) error {
	newEmail = normalizeEmail(newEmail)
	if newEmail == "" {
		return errors.New("new email required")
	}
	u, err := s.repo.GetByID(ctx, userID)
	if err != nil {
		return err
	}
	if normalizeEmail(u.Email) == newEmail {
		return errors.New("new email must differ from current")
	}
	if _, err := s.repo.GetByEmail(ctx, newEmail); err == nil {
		return repository.ErrDuplicateEmail
	} else if !errors.Is(err, repository.ErrUserNotFound) {
		return err
	}
	code := generateCode(s.authCfg.OTPLength)
	uid := userID
	vc := &domain.VerificationCode{
		UserID:    &uid,
		Target:    newEmail,
		Purpose:   domain.PurposeEmailChange,
		Code:      code,
		ExpiresAt: time.Now().Add(s.authCfg.CodeTTL),
	}
	if err := s.vrfRepo.Create(ctx, vc); err != nil {
		return err
	}
	if err := s.sendCodeEmail(ctx, userID, newEmail, code, domain.PurposeEmailChange, ""); err != nil {
		log.Error().Err(err).Str("to", newEmail).Msg("не удалось отправить код смены email")
	}
	if u.Email != "" {
		if err := s.mailer.Send(ctx, u.Email, "Смена email", "На ваш аккаунт запрошена смена email на "+newEmail); err != nil {
			log.Error().Err(err).Str("to", u.Email).Msg("не удалось отправить уведомление о смене email")
		}
	}
	return nil
}

// ChangeEmail подтверждает смену email кодом, отправленным на новый адрес.
func (s *AuthService) ChangeEmail(ctx context.Context, userID, newEmail, code string) error {
	newEmail = normalizeEmail(newEmail)
	u, err := s.repo.GetByID(ctx, userID)
	if err != nil {
		return err
	}
	if normalizeEmail(u.Email) != newEmail {
		if _, err := s.repo.GetByEmail(ctx, newEmail); err == nil {
			return repository.ErrDuplicateEmail
		} else if !errors.Is(err, repository.ErrUserNotFound) {
			return err
		}
	}
	vc, err := s.vrfRepo.FindValid(ctx, newEmail, domain.PurposeEmailChange, code)
	if err != nil {
		return errors.New("invalid or expired code")
	}
	_ = s.vrfRepo.MarkUsed(ctx, vc.ID)
	u.Email = newEmail
	u.EmailVerified = true
	return s.repo.Update(ctx, u)
}

// RequestPhoneChange отправляет OTP для подтверждения смены номера телефона.
func (s *AuthService) RequestPhoneChange(ctx context.Context, userID, newPhone string) error {
	if newPhone == "" {
		return errors.New("new phone required")
	}
	u, err := s.repo.GetByID(ctx, userID)
	if err != nil {
		return err
	}
	if u.Phone == newPhone {
		return errors.New("new phone must differ from current")
	}
	target := newPhone
	if u.Email != "" {
		target = u.Email
	}
	code := generateCode(s.authCfg.OTPLength)
	uid := userID
	vc := &domain.VerificationCode{
		UserID:    &uid,
		Target:    target,
		Purpose:   domain.PurposePhoneChange,
		Code:      code,
		ExpiresAt: time.Now().Add(s.authCfg.CodeTTL),
	}
	if err := s.vrfRepo.Create(ctx, vc); err != nil {
		return err
	}
	if err := s.sendCodeEmail(ctx, userID, target, code, domain.PurposePhoneChange, ""); err != nil {
		log.Error().Err(err).Str("to", target).Msg("не удалось отправить код смены телефона")
	}
	return nil
}

// ChangePhone подтверждает смену телефона кодом.
func (s *AuthService) ChangePhone(ctx context.Context, userID, newPhone, code string) error {
	u, err := s.repo.GetByID(ctx, userID)
	if err != nil {
		return err
	}
	target := newPhone
	if u.Email != "" {
		target = u.Email
	}
	vc, err := s.vrfRepo.FindValid(ctx, target, domain.PurposePhoneChange, code)
	if err != nil {
		return errors.New("invalid or expired code")
	}
	_ = s.vrfRepo.MarkUsed(ctx, vc.ID)
	u.Phone = newPhone
	u.PhoneVerified = true
	return s.repo.Update(ctx, u)
}

// Enable2FA генерирует TOTP-секрет и включает двухфакторную аутентификацию.
// Возвращает секрет и otpauth-URL (для отображения QR-кода в клиенте).
func (s *AuthService) Enable2FA(ctx context.Context, userID string) (string, string, error) {
	u, err := s.repo.GetByID(ctx, userID)
	if err != nil {
		return "", "", err
	}
	key, err := totp.Generate(totp.GenerateOpts{
		Issuer:      "Jeogram",
		AccountName: u.Email,
	})
	if err != nil {
		return "", "", err
	}
	u.TOTPSecret = key.Secret()
	u.TwoFactorEnabled = true
	if err := s.repo.Update(ctx, u); err != nil {
		return "", "", err
	}
	return key.Secret(), key.URL(), nil
}

// Disable2FA выключает двухфакторную аутентификацию.
func (s *AuthService) Disable2FA(ctx context.Context, userID string) error {
	u, err := s.repo.GetByID(ctx, userID)
	if err != nil {
		return err
	}
	u.TwoFactorEnabled = false
	u.TOTPSecret = ""
	return s.repo.Update(ctx, u)
}

// Verify2FA подтверждает OTP-код и выдаёт пару токенов.
func (s *AuthService) Verify2FA(ctx context.Context, challengeToken, code string) (*domain.AuthResult, error) {
	claims, err := s.jwt.Parse2FA(challengeToken)
	if err != nil {
		return nil, errors.New("invalid or expired 2fa token")
	}
	u, err := s.repo.GetByID(ctx, claims.UserID)
	if err != nil {
		return nil, err
	}
	if !u.TwoFactorEnabled || u.TOTPSecret == "" {
		return nil, errors.New("2fa not enabled")
	}
	if !totp.Validate(code, u.TOTPSecret) {
		return nil, errors.New("invalid otp code")
	}
	return s.issue(ctx, u)
}

func (s *AuthService) issue(ctx context.Context, u *domain.User) (*domain.AuthResult, error) {
	pair, err := s.jwt.GeneratePair(u.ID, u.Email)
	if err != nil {
		return nil, err
	}
	if s.cache != nil {
		_ = s.cache.Set(ctx, refreshKey(u.ID), pair.RefreshToken, 7*24*time.Hour)
	}
	return &domain.AuthResult{
		User:         domain.ToPublic(u),
		AccessToken:  pair.AccessToken,
		RefreshToken: pair.RefreshToken,
	}, nil
}

func refreshKey(userID string) string {
	return fmt.Sprintf("auth:refresh:%s", userID)
}
