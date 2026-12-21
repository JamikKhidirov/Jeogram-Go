package service

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jeogram/messenger/internal/config"
	authdomain "github.com/jeogram/messenger/internal/modules/auth/domain"
	authrepo "github.com/jeogram/messenger/internal/modules/auth/repository"
	"github.com/jeogram/messenger/internal/modules/bot/domain"
	"github.com/jeogram/messenger/internal/modules/bot/repository"
	chatrepo "github.com/jeogram/messenger/internal/modules/chat/repository"
	messagedomain "github.com/jeogram/messenger/internal/modules/message/domain"
	"github.com/jeogram/messenger/internal/pkg/auth"
	"github.com/rs/zerolog/log"
)

// ErrForbidden indicates the caller does not own the bot.
var ErrForbidden = errors.New("forbidden")

// BotService implements bot management, tokens and webhook delivery.
type BotService struct {
	repo   *repository.BotRepository
	users  *authrepo.UserRepository
	chats  *chatrepo.ChatRepository
	jwt    *auth.JWT
	cfg    config.BotConfig
	client *http.Client
}

func NewBotService(repo *repository.BotRepository, users *authrepo.UserRepository, chats *chatrepo.ChatRepository, jwt *auth.JWT, cfg config.BotConfig) *BotService {
	return &BotService{repo: repo, users: users, chats: chats, jwt: jwt, cfg: cfg, client: &http.Client{Timeout: 5 * time.Second}}
}

func normalizeUsername(raw string) (string, error) {
	u := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "@")))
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

func validateWebhookURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("webhook_url must be a valid http(s) URL")
	}
	return nil
}

func randomSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func (s *BotService) tokenTTL() time.Duration {
	if s.cfg.TokenTTL > 0 {
		return s.cfg.TokenTTL
	}
	return 365 * 24 * time.Hour
}

func (s *BotService) issueToken(b *domain.Bot, email string) (string, error) {
	return s.jwt.GenerateBotToken(b.UserID, email, b.TokenVersion, s.tokenTTL())
}

// CreateBot создаёт бота (пользователь с ролью bot) и возвращает токен.
func (s *BotService) CreateBot(ctx context.Context, ownerID string, req domain.CreateBotRequest) (*domain.BotWithToken, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, errors.New("name is required")
	}
	username, err := normalizeUsername(req.Username)
	if err != nil {
		return nil, err
	}
	if err := validateWebhookURL(req.WebhookURL); err != nil {
		return nil, err
	}
	if _, err := s.users.GetByUsername(ctx, username); err == nil {
		return nil, authrepo.ErrDuplicateUsername
	} else if !errors.Is(err, authrepo.ErrUserNotFound) {
		return nil, err
	}
	u := &authdomain.User{
		Email:         username + "@bot.jeogram.local",
		Username:      username,
		DisplayName:   name,
		Bio:           req.Description,
		EmailVerified: true,
		Status:        authdomain.StatusActive,
		Role:          authdomain.RoleBot,
	}
	if err := s.users.Create(ctx, u); err != nil {
		return nil, err
	}
	bot := &domain.Bot{
		UserID:        u.ID,
		OwnerID:       ownerID,
		Name:          name,
		Username:      username,
		Description:   req.Description,
		WebhookURL:    strings.TrimSpace(req.WebhookURL),
		WebhookSecret: randomSecret(),
		TokenVersion:  1,
		Active:        true,
	}
	if err := s.repo.Create(ctx, bot); err != nil {
		_ = s.users.Delete(ctx, u.ID)
		return nil, err
	}
	token, err := s.issueToken(bot, u.Email)
	if err != nil {
		return nil, err
	}
	return &domain.BotWithToken{PublicBot: bot.ToPublic(), Token: token}, nil
}

// ListBots возвращает ботов владельца.
func (s *BotService) ListBots(ctx context.Context, ownerID string) ([]domain.PublicBot, error) {
	bots, err := s.repo.ListByOwner(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.PublicBot, 0, len(bots))
	for i := range bots {
		out = append(out, bots[i].ToPublic())
	}
	return out, nil
}

func (s *BotService) ownedBot(ctx context.Context, ownerID, botID string) (*domain.Bot, error) {
	bot, err := s.repo.Get(ctx, botID)
	if err != nil {
		return nil, err
	}
	if bot.OwnerID != ownerID {
		return nil, ErrForbidden
	}
	return bot, nil
}

// GetBot возвращает бота владельца.
func (s *BotService) GetBot(ctx context.Context, ownerID, botID string) (*domain.PublicBot, error) {
	bot, err := s.ownedBot(ctx, ownerID, botID)
	if err != nil {
		return nil, err
	}
	p := bot.ToPublic()
	return &p, nil
}

// UpdateBot обновляет имя, описание, webhook и активность бота.
func (s *BotService) UpdateBot(ctx context.Context, ownerID, botID string, req domain.UpdateBotRequest) (*domain.PublicBot, error) {
	bot, err := s.ownedBot(ctx, ownerID, botID)
	if err != nil {
		return nil, err
	}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			return nil, errors.New("name cannot be empty")
		}
		bot.Name = name
	}
	if req.Description != nil {
		bot.Description = *req.Description
	}
	if req.WebhookURL != nil {
		if err := validateWebhookURL(*req.WebhookURL); err != nil {
			return nil, err
		}
		bot.WebhookURL = strings.TrimSpace(*req.WebhookURL)
	}
	if req.Active != nil {
		bot.Active = *req.Active
	}
	if err := s.repo.Update(ctx, bot); err != nil {
		return nil, err
	}
	p := bot.ToPublic()
	return &p, nil
}

// DeleteBot удаляет бота и связанного пользователя.
func (s *BotService) DeleteBot(ctx context.Context, ownerID, botID string) error {
	bot, err := s.ownedBot(ctx, ownerID, botID)
	if err != nil {
		return err
	}
	if err := s.repo.Delete(ctx, bot.ID); err != nil {
		return err
	}
	_ = s.users.Delete(ctx, bot.UserID)
	return nil
}

// RotateToken выпускает новый токен и инвалидирует старые.
func (s *BotService) RotateToken(ctx context.Context, ownerID, botID string) (*domain.BotWithToken, error) {
	bot, err := s.ownedBot(ctx, ownerID, botID)
	if err != nil {
		return nil, err
	}
	version, err := s.repo.IncrementTokenVersion(ctx, bot.ID)
	if err != nil {
		return nil, err
	}
	bot.TokenVersion = version
	u, err := s.users.GetByID(ctx, bot.UserID)
	if err != nil {
		return nil, err
	}
	token, err := s.issueToken(bot, u.Email)
	if err != nil {
		return nil, err
	}
	return &domain.BotWithToken{PublicBot: bot.ToPublic(), Token: token}, nil
}

// ValidateBotToken проверяет активность бота и версию токена (callback для JWT).
func (s *BotService) ValidateBotToken(userID string, version int) error {
	bot, err := s.repo.GetByUserID(context.Background(), userID)
	if err != nil {
		return errors.New("bot not found")
	}
	if !bot.Active {
		return errors.New("bot is disabled")
	}
	if bot.TokenVersion != version {
		return errors.New("bot token revoked")
	}
	return nil
}

// SignPayload возвращает HMAC-SHA256 подпись тела вебхука в формате "sha256=<hex>".
func SignPayload(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// HandleMessage доставляет сообщение в вебхуки всех активных ботов-участников чата.
func (s *BotService) HandleMessage(ctx context.Context, msg *messagedomain.Message) {
	if msg == nil || s.chats == nil {
		return
	}
	participants, err := s.chats.Participants(ctx, msg.ChatID)
	if err != nil {
		return
	}
	bots, err := s.repo.FindActiveByUserIDs(ctx, participants)
	if err != nil {
		return
	}
	for i := range bots {
		bot := bots[i]
		if bot.WebhookURL == "" || bot.UserID == msg.SenderID {
			continue
		}
		go s.dispatchWebhook(bot, msg)
	}
}

func (s *BotService) dispatchWebhook(bot domain.Bot, msg *messagedomain.Message) {
	defer func() {
		if rec := recover(); rec != nil {
			log.Error().Interface("panic", rec).Str("bot_id", bot.ID).Msg("bot webhook panic")
		}
	}()
	payload := map[string]interface{}{
		"event":  "message.created",
		"bot_id": bot.ID,
		"message": map[string]interface{}{
			"id":         msg.ID,
			"chat_id":    msg.ChatID,
			"sender_id":  msg.SenderID,
			"type":       string(msg.Type),
			"text":       msg.Text,
			"media_url":  msg.MediaURL,
			"created_at": msg.CreatedAt.UTC().Format(time.RFC3339),
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, bot.WebhookURL, bytes.NewReader(body))
	if err != nil {
		log.Warn().Err(err).Str("bot_id", bot.ID).Msg("bot webhook request build failed")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "JeogramBot/1.0")
	req.Header.Set("X-Jeogram-Bot", bot.ID)
	req.Header.Set("X-Jeogram-Event", "message.created")
	if bot.WebhookSecret != "" {
		req.Header.Set("X-Jeogram-Signature", SignPayload(bot.WebhookSecret, body))
	}
	resp, err := s.client.Do(req)
	if err != nil {
		log.Warn().Err(err).Str("bot_id", bot.ID).Msg("bot webhook delivery failed")
		return
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		log.Warn().Int("status", resp.StatusCode).Str("bot_id", bot.ID).Msg("bot webhook returned non-2xx")
	}
}
