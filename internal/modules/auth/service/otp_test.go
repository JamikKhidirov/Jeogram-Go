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

func TestAuthService_RequestPhoneOTPUnknownPhone(t *testing.T) {
	db := testutil.NewTestDB(t)
	repo := repository.NewUserRepository(db)
	vrfRepo := repository.NewVerificationRepository(db)
	jwt := auth.NewJWT(config.JWTConfig{AccessSecret: "a", RefreshSecret: "r", AccessTTL: 0, RefreshTTL: 0})
	svc := NewAuthService(repo, vrfRepo, jwt, nil, mail.New(config.SMTPConfig{}), config.AuthConfig{OTPLength: 6, CodeTTL: 10 * 60e9}, nil, nil)
	ctx := context.Background()

	if err := svc.RequestPhoneOTP(ctx, "+79990000001"); err != nil {
		t.Fatalf("RequestPhoneOTP unknown phone: %v", err)
	}
	// Requesting again must replace the previous code and still succeed.
	if err := svc.RequestPhoneOTP(ctx, "+79990000001"); err != nil {
		t.Fatalf("RequestPhoneOTP second call: %v", err)
	}
	var vc domain.VerificationCode
	if err := db.Where("target = ? AND purpose = ?", "+79990000001", domain.PurposePhoneOTP).First(&vc).Error; err != nil {
		t.Fatalf("expected stored verification code: %v", err)
	}
	if vc.UserID != nil {
		t.Fatalf("unknown phone code must have NULL user_id, got %q", *vc.UserID)
	}

	// Invalid code for an unknown phone is still rejected as invalid credentials.
	if _, err := svc.LoginPhone(ctx, "+79990000001", "000000"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("LoginPhone unknown phone error = %v, want ErrInvalidCredentials", err)
	}

	// A phone belonging to an existing user targets their email for delivery.
	if _, err := svc.Register(ctx, domain.RegisterRequest{
		Email:    "phone@example.com",
		Username: "phoneowner",
		Password: "password123",
		Phone:    "+79990000002",
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if err := svc.RequestPhoneOTP(ctx, "+79990000002"); err != nil {
		t.Fatalf("RequestPhoneOTP existing phone: %v", err)
	}
	var vc2 domain.VerificationCode
	if err := db.Where("target = ? AND purpose = ?", "phone@example.com", domain.PurposePhoneOTP).First(&vc2).Error; err != nil {
		t.Fatalf("expected code targeted at user's email: %v", err)
	}
	if vc2.UserID == nil || *vc2.UserID == "" {
		t.Fatal("existing user's OTP code must reference user_id")
	}
}
