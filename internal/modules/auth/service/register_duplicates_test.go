package service

import (
	"context"
	"errors"
	"testing"

	"github.com/jeogram/messenger/internal/config"
	"github.com/jeogram/messenger/internal/modules/auth/domain"
	"github.com/jeogram/messenger/internal/modules/auth/repository"
	"github.com/jeogram/messenger/internal/pkg/auth"
	"github.com/jeogram/messenger/internal/pkg/mail"
	"github.com/jeogram/messenger/internal/testutil"
)

func TestAuthService_RegisterDuplicateCases(t *testing.T) {
	db := testutil.NewTestDB(t)
	repo := repository.NewUserRepository(db)
	jwt := auth.NewJWT(config.JWTConfig{AccessSecret: "a", RefreshSecret: "r", AccessTTL: 0, RefreshTTL: 0})
	vrfRepo := repository.NewVerificationRepository(db)
	mailer := mail.New(config.SMTPConfig{})
	svc := NewAuthService(repo, vrfRepo, jwt, nil, mailer, config.AuthConfig{OTPLength: 6, CodeTTL: 10 * 60e9}, nil, nil)
	ctx := context.Background()

	if _, err := svc.Register(ctx, domain.RegisterRequest{
		Email:    "  MixedCase@Example.com ",
		Username: "  CaseUser  ",
		Password: "password123",
	}); err != nil {
		t.Fatalf("register: %v", err)
	}
	u, err := repo.GetByEmail(ctx, "mixedcase@example.com")
	if err != nil {
		t.Fatalf("get by email: %v", err)
	}
	if u.Username != "CaseUser" {
		t.Fatalf("username = %q, want trimmed CaseUser", u.Username)
	}

	// Same username in a different case must conflict even though the exact
	// unique index in PostgreSQL/SQLite is case-sensitive.
	_, err = svc.Register(ctx, domain.RegisterRequest{
		Email:    "fresh@example.com",
		Username: "caseuser",
		Password: "password123",
	})
	if !errors.Is(err, repository.ErrDuplicateUsername) {
		t.Fatalf("case-insensitive duplicate username err = %v, want ErrDuplicateUsername", err)
	}

	// Same email in a different case must conflict.
	_, err = svc.Register(ctx, domain.RegisterRequest{
		Email:    "MIXEDCASE@example.com",
		Username: "freshname",
		Password: "password123",
	})
	if !errors.Is(err, repository.ErrDuplicateEmail) {
		t.Fatalf("case-insensitive duplicate email err = %v, want ErrDuplicateEmail", err)
	}

	// Both collisions are reported together so the client can highlight both fields.
	_, err = svc.Register(ctx, domain.RegisterRequest{
		Email:    "MIXEDCASE@example.com",
		Username: "caseuser",
		Password: "password123",
	})
	if !errors.Is(err, repository.ErrDuplicateBoth) {
		t.Fatalf("both duplicates err = %v, want ErrDuplicateBoth", err)
	}
}
