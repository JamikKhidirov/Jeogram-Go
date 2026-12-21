package service

import (
	"context"
	"testing"
	"time"

	"github.com/jeogram/messenger/internal/config"
	authrepo "github.com/jeogram/messenger/internal/modules/auth/repository"
	"github.com/jeogram/messenger/internal/modules/bot/domain"
	botrepo "github.com/jeogram/messenger/internal/modules/bot/repository"
	chatrepo "github.com/jeogram/messenger/internal/modules/chat/repository"
	"github.com/jeogram/messenger/internal/pkg/auth"
	"github.com/jeogram/messenger/internal/testutil"
)

func TestBotLifecycleAndTokenValidation(t *testing.T) {
	db := testutil.NewTestDB(t)
	users := authrepo.NewUserRepository(db)
	chats := chatrepo.NewChatRepository(db)
	jwtSvc := auth.NewJWT(config.JWTConfig{
		AccessSecret: "access", RefreshSecret: "refresh", AccessTTL: time.Hour, RefreshTTL: time.Hour, Issuer: "test",
	})
	svc := NewBotService(botrepo.NewBotRepository(db), users, chats, jwtSvc, config.BotConfig{TokenTTL: time.Hour})
	jwtSvc.SetBotTokenValidator(svc.ValidateBotToken)
	ctx := context.Background()

	created, err := svc.CreateBot(ctx, "owner-1", domain.CreateBotRequest{
		Name: "Helper", Username: "@Helper_Bot", Description: "does things", WebhookURL: "https://example.com/hook",
	})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}
	if created.Username != "helper_bot" || created.Token == "" || created.TokenVersion != 1 {
		t.Fatalf("unexpected created bot: %+v", created)
	}
	if _, err := svc.CreateBot(ctx, "owner-2", domain.CreateBotRequest{Name: "Dup", Username: "helper_bot"}); err == nil {
		t.Fatal("expected duplicate username error")
	}

	// Bot token works and has scope bot.
	claims, err := jwtSvc.ParseBotToken(created.Token)
	if err != nil {
		t.Fatalf("ParseBotToken: %v", err)
	}
	if claims.UserID != created.UserID || claims.Scope != "bot" || claims.TokenVersion != 1 {
		t.Fatalf("unexpected claims: %+v", claims)
	}
	// Обычный токен пользователя не принимается как токен бота.
	pair, err := jwtSvc.GeneratePair("u1", "u1@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := jwtSvc.ParseBotToken(pair.AccessToken); err == nil {
		t.Fatal("user token must not parse as bot token")
	}

	// Другой владелец не может управлять ботом.
	if _, err := svc.GetBot(ctx, "owner-2", created.ID); err != ErrForbidden {
		t.Fatalf("expected forbidden, got %v", err)
	}
	if _, err := svc.UpdateBot(ctx, "owner-1", created.ID, domain.UpdateBotRequest{Active: boolPtr(false)}); err != nil {
		t.Fatalf("UpdateBot: %v", err)
	}
	if _, err := jwtSvc.ParseBotToken(created.Token); err == nil {
		t.Fatal("disabled bot token must be rejected")
	}
	if _, err := svc.UpdateBot(ctx, "owner-1", created.ID, domain.UpdateBotRequest{Active: boolPtr(true)}); err != nil {
		t.Fatalf("re-enable: %v", err)
	}

	// Ротация инвалидирует старый токен.
	rotated, err := svc.RotateToken(ctx, "owner-1", created.ID)
	if err != nil {
		t.Fatalf("RotateToken: %v", err)
	}
	if rotated.TokenVersion != 2 || rotated.Token == created.Token {
		t.Fatalf("unexpected rotated bot: %+v", rotated)
	}
	if _, err := jwtSvc.ParseBotToken(created.Token); err == nil {
		t.Fatal("old bot token must be rejected after rotation")
	}
	if _, err := jwtSvc.ParseBotToken(rotated.Token); err != nil {
		t.Fatalf("new bot token rejected: %v", err)
	}

	list, err := svc.ListBots(ctx, "owner-1")
	if err != nil || len(list) != 1 {
		t.Fatalf("ListBots: %v len=%d", err, len(list))
	}
	if err := svc.DeleteBot(ctx, "owner-1", created.ID); err != nil {
		t.Fatalf("DeleteBot: %v", err)
	}
	if _, err := jwtSvc.ParseBotToken(rotated.Token); err == nil {
		t.Fatal("deleted bot token must be rejected")
	}
}

func boolPtr(v bool) *bool { return &v }

func TestSignPayload(t *testing.T) {
	sig := SignPayload("secret", []byte(`{"a":1}`))
	if sig == "" || sig[:7] != "sha256=" {
		t.Fatalf("unexpected signature: %q", sig)
	}
	if sig == SignPayload("other", []byte(`{"a":1}`)) {
		t.Fatal("different secrets must produce different signatures")
	}
}
