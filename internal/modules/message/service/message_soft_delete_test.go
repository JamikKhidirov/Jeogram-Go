package service

import (
	"context"
	"errors"
	"testing"

	chatdomain "github.com/jeogram/messenger/internal/modules/chat/domain"
	"github.com/jeogram/messenger/internal/modules/message/domain"
	msgrepo "github.com/jeogram/messenger/internal/modules/message/repository"
)

func TestMessageServiceDeletedAndInvalidIDLookups(t *testing.T) {
	svc, chatRepo, _ := newFeatureService(t)
	ctx := context.Background()
	chat := &chatdomain.Chat{Type: chatdomain.ChatTypePrivate}
	if err := chatRepo.Create(ctx, chat, []string{"u1", "u2"}); err != nil {
		t.Fatal(err)
	}
	msg, err := svc.Send(ctx, "u1", domain.SendMessageRequest{ChatID: chat.ID, Type: "text", Text: "to delete"})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if err := svc.Delete(ctx, msg.ID, "u1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := svc.Get(ctx, msg.ID, "u1"); !errors.Is(err, msgrepo.ErrMessageNotFound) {
		t.Fatalf("Get deleted message error = %v, want ErrMessageNotFound", err)
	}
	if _, err := svc.repo.ReplyPreview(ctx, msg.ID); err != nil {
		t.Fatalf("ReplyPreview deleted message: %v", err)
	}
	if _, err := svc.Get(ctx, "not-a-uuid", "u1"); !errors.Is(err, msgrepo.ErrMessageNotFound) {
		t.Fatalf("Get invalid id error = %v, want ErrMessageNotFound", err)
	}
	byIDs, err := svc.repo.MessagesByIDs(ctx, []string{msg.ID})
	if err != nil {
		t.Fatalf("MessagesByIDs: %v", err)
	}
	if _, ok := byIDs[msg.ID]; ok {
		t.Fatal("deleted message must not be returned by MessagesByIDs")
	}
}
