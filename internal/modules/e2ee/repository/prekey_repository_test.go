package repository

import (
	"context"
	"errors"
	"testing"

	"github.com/jeogram/messenger/internal/modules/e2ee/domain"
	"github.com/jeogram/messenger/internal/testutil"
)

func TestPreKeyRepositoryClaimOneOrderAndExhaustion(t *testing.T) {
	db := testutil.NewTestDB(t)
	if err := db.AutoMigrate(&domain.PreKey{}); err != nil {
		t.Fatalf("migrate prekeys: %v", err)
	}
	repo := NewPreKeyRepository(db)
	ctx := context.Background()
	const userID = "00000000-0000-0000-0000-000000000001"
	if err := repo.Upsert(ctx, userID, []domain.PreKeyItem{
		{KeyID: "k2", PublicKey: "pub2", SignatureKey: "sig2"},
		{KeyID: "k1", PublicKey: "pub1", SignatureKey: "sig1"},
	}); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	first, err := repo.ClaimOne(ctx, userID)
	if err != nil {
		t.Fatalf("ClaimOne #1: %v", err)
	}
	second, err := repo.ClaimOne(ctx, userID)
	if err != nil {
		t.Fatalf("ClaimOne #2: %v", err)
	}
	if first.KeyID == second.KeyID {
		t.Fatalf("one-time prekey returned twice: %q", first.KeyID)
	}
	if _, err := repo.ClaimOne(ctx, userID); !errors.Is(err, ErrNoPreKey) {
		t.Fatalf("exhausted ClaimOne error = %v, want ErrNoPreKey", err)
	}
	if _, err := repo.ClaimOne(ctx, "not-a-uuid"); !errors.Is(err, ErrNoPreKey) {
		t.Fatalf("invalid user ClaimOne error = %v, want ErrNoPreKey", err)
	}
}
