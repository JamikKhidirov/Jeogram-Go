package auth

import (
	"errors"
	"testing"
	"time"

	"github.com/jeogram/messenger/internal/config"
)

func TestJWTBotTokensAndScopes(t *testing.T) {
	cfg := config.JWTConfig{
		AccessSecret: "access-secret", RefreshSecret: "refresh-secret",
		AccessTTL: time.Hour, RefreshTTL: 24 * time.Hour, Issuer: "jeogram",
	}
	j := NewJWT(cfg)
	botToken, err := j.GenerateBotToken("bot-user", "bot@example.com", 3, time.Hour)
	if err != nil {
		t.Fatalf("GenerateBotToken: %v", err)
	}
	if _, err := j.ParseAccess(botToken); err == nil {
		t.Fatal("bot token must be rejected when validator is not configured")
	}
	checked := false
	j.SetBotTokenValidator(func(userID string, version int) error {
		checked = true
		if userID == "bot-user" && version == 3 {
			return nil
		}
		return errors.New("rejected")
	})
	claims, err := j.ParseBotToken(botToken)
	if err != nil || !checked || claims.Scope != "bot" || claims.TokenVersion != 3 {
		t.Fatalf("ParseBotToken: %+v err=%v checked=%v", claims, err, checked)
	}
	pair, _ := j.GeneratePair("u1", "u1@example.com")
	if _, err := j.ParseBotToken(pair.AccessToken); err == nil {
		t.Fatal("user token must not parse as bot token")
	}
	twoFA, err := j.Generate2FA("u1", "u1@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := j.ParseAccess(twoFA); err == nil {
		t.Fatal("2fa challenge token must not be accepted as access")
	}
	if _, err := j.ParseAccess(botToken + "x"); err == nil {
		t.Fatal("tampered token must be rejected")
	}
}
