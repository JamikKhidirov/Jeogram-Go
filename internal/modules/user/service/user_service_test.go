package service

import (
	"context"
	"errors"
	"testing"

	authdomain "github.com/jeogram/messenger/internal/modules/auth/domain"
	"github.com/jeogram/messenger/internal/modules/auth/repository"
	chatrepo "github.com/jeogram/messenger/internal/modules/chat/repository"
	contactrepo "github.com/jeogram/messenger/internal/modules/contact/repository"
	notificationrepo "github.com/jeogram/messenger/internal/modules/notification/repository"
	"github.com/jeogram/messenger/internal/modules/user/domain"
	userrepo "github.com/jeogram/messenger/internal/modules/user/repository"
	"github.com/jeogram/messenger/internal/testutil"
)

func TestUserService_BlockUnblock(t *testing.T) {
	db := testutil.NewTestDB(t)
	userRepo := repository.NewUserRepository(db)
	settingsRepo := userrepo.NewSettingsRepository(db)
	contactRepo := contactrepo.NewContactRepository(db)
	chatRepo := chatrepo.NewChatRepository(db)
	deviceRepo := notificationrepo.NewDeviceRepository(db)
	svc := NewUserService(userRepo, settingsRepo, contactRepo, chatRepo, deviceRepo)
	ctx := context.Background()

	// u1 не может заблокировать самого себя.
	if err := svc.Block(ctx, "u1", "u1"); err == nil {
		t.Fatal("ожидалась ошибка блокировки себя")
	}

	if err := svc.Block(ctx, "u1", "u2"); err != nil {
		t.Fatalf("block: %v", err)
	}
	blocks, err := svc.ListBlocks(ctx, "u1")
	if err != nil {
		t.Fatalf("list blocks: %v", err)
	}
	if len(blocks) != 1 || blocks[0].BlockedID != "u2" {
		t.Fatalf("ожидалась 1 блокировка u2, получено: %+v", blocks)
	}
	if err := svc.Unblock(ctx, "u1", "u2"); err != nil {
		t.Fatalf("unblock: %v", err)
	}
	blocks, _ = svc.ListBlocks(ctx, "u1")
	if len(blocks) != 0 {
		t.Fatalf("ожидалось 0 блокировок после unblock, получено %d", len(blocks))
	}
}

func TestUserService_UpdateProfileDuplicateUsernameCaseInsensitive(t *testing.T) {
	db := testutil.NewTestDB(t)
	userRepo := repository.NewUserRepository(db)
	settingsRepo := userrepo.NewSettingsRepository(db)
	contactRepo := contactrepo.NewContactRepository(db)
	chatRepo := chatrepo.NewChatRepository(db)
	deviceRepo := notificationrepo.NewDeviceRepository(db)
	svc := NewUserService(userRepo, settingsRepo, contactRepo, chatRepo, deviceRepo)
	ctx := context.Background()

	u1 := &authdomain.User{Email: "dup1@example.com", Username: "TakenName", PasswordHash: "x", Status: authdomain.StatusActive, Role: authdomain.RoleUser}
	u2 := &authdomain.User{Email: "dup2@example.com", Username: "otheruser", PasswordHash: "x", Status: authdomain.StatusActive, Role: authdomain.RoleUser}
	if err := userRepo.Create(ctx, u1); err != nil {
		t.Fatalf("create u1: %v", err)
	}
	if err := userRepo.Create(ctx, u2); err != nil {
		t.Fatalf("create u2: %v", err)
	}

	if _, err := svc.UpdateProfile(ctx, u2.ID, domain.UpdateProfileRequest{Username: " takenname "}); !errors.Is(err, repository.ErrDuplicateUsername) {
		t.Fatalf("duplicate username err = %v, want ErrDuplicateUsername", err)
	}
	if _, err := svc.UpdateProfile(ctx, u1.ID, domain.UpdateProfileRequest{Username: "TakenName"}); err != nil {
		t.Fatalf("updating own username must be allowed: %v", err)
	}
}
