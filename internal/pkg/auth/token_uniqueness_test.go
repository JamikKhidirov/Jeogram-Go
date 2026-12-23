package auth

import (
	"testing"
	"time"

	"github.com/jeogram/messenger/internal/config"
)

func TestJWTGeneratedTokensAreUnique(t *testing.T) {
	j := NewJWT(config.JWTConfig{
		AccessSecret:  "access-secret",
		RefreshSecret: "refresh-secret",
		AccessTTL:     time.Hour,
		RefreshTTL:    24 * time.Hour,
		Issuer:        "jeogram",
	})

	p1, err := j.GeneratePair("user-1", "user@example.com")
	if err != nil {
		t.Fatalf("GeneratePair #1: %v", err)
	}
	p2, err := j.GeneratePair("user-1", "user@example.com")
	if err != nil {
		t.Fatalf("GeneratePair #2: %v", err)
	}
	if p1.AccessToken == p2.AccessToken {
		t.Fatal("access tokens issued back-to-back must be unique")
	}
	if p1.RefreshToken == p2.RefreshToken {
		t.Fatal("refresh tokens issued back-to-back must be unique")
	}
	ac, err := j.ParseAccess(p1.AccessToken)
	if err != nil {
		t.Fatalf("ParseAccess: %v", err)
	}
	rc, err := j.ParseRefresh(p1.RefreshToken)
	if err != nil {
		t.Fatalf("ParseRefresh: %v", err)
	}
	if ac.ID == "" || rc.ID == "" {
		t.Fatalf("token IDs must be populated: access=%q refresh=%q", ac.ID, rc.ID)
	}

	j.SetBotTokenValidator(func(userID string, version int) error { return nil })
	b1, err := j.GenerateBotToken("bot-1", "bot@example.com", 1, time.Hour)
	if err != nil {
		t.Fatalf("GenerateBotToken #1: %v", err)
	}
	b2, err := j.GenerateBotToken("bot-1", "bot@example.com", 1, time.Hour)
	if err != nil {
		t.Fatalf("GenerateBotToken #2: %v", err)
	}
	if b1 == b2 {
		t.Fatal("bot tokens issued back-to-back must be unique")
	}
	bc, err := j.ParseBotToken(b1)
	if err != nil {
		t.Fatalf("ParseBotToken: %v", err)
	}
	if bc.ID == "" {
		t.Fatal("bot token ID must be populated")
	}

	f1, err := j.Generate2FA("user-1", "user@example.com")
	if err != nil {
		t.Fatalf("Generate2FA #1: %v", err)
	}
	f2, err := j.Generate2FA("user-1", "user@example.com")
	if err != nil {
		t.Fatalf("Generate2FA #2: %v", err)
	}
	if f1 == f2 {
		t.Fatal("2FA tokens issued back-to-back must be unique")
	}
	fc, err := j.Parse2FA(f1)
	if err != nil {
		t.Fatalf("Parse2FA: %v", err)
	}
	if fc.ID == "" {
		t.Fatal("2FA token ID must be populated")
	}
}
