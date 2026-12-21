package service

import (
	"context"
	"testing"

	"github.com/jeogram/messenger/internal/modules/chat/domain"
	"github.com/jeogram/messenger/internal/modules/chat/repository"
	"github.com/jeogram/messenger/internal/testutil"
)

func TestChatService_Channels(t *testing.T) {
	db := testutil.NewTestDB(t)
	repo := repository.NewChatRepository(db)
	svc := NewChatService(repo, nil)
	ctx := context.Background()

	ch, err := svc.CreateChannel(ctx, "owner", domain.CreateChannelRequest{
		Title: "News", Username: "@News_Channel", Description: "updates", DefaultTTLSeconds: 60,
	})
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	if ch.Type != domain.ChatTypeChannel || ch.Username != "news_channel" || ch.Subscribers != 1 || ch.DefaultTTLSeconds != 60 {
		t.Fatalf("unexpected channel: %+v", ch)
	}
	if _, err := svc.CreateChannel(ctx, "other", domain.CreateChannelRequest{Title: "Dup", Username: "news_channel"}); err == nil {
		t.Fatal("expected username conflict")
	}

	// Поиск и получение по username.
	found, err := svc.SearchChannels(ctx, "subscriber", "news", 10)
	if err != nil || len(found) != 1 || found[0].ID != ch.ID {
		t.Fatalf("SearchChannels: %v %+v", err, found)
	}
	byName, err := svc.GetChannel(ctx, "@news_channel", "subscriber")
	if err != nil || byName.ID != ch.ID {
		t.Fatalf("GetChannel by username: %v %+v", err, byName)
	}

	// Подписка/отписка.
	sub, err := svc.SubscribeChannel(ctx, ch.ID, "subscriber")
	if err != nil {
		t.Fatalf("SubscribeChannel: %v", err)
	}
	if sub.Subscribers != 2 {
		t.Fatalf("expected 2 subscribers, got %d", sub.Subscribers)
	}
	if err := svc.UnsubscribeChannel(ctx, ch.ID, "subscriber"); err != nil {
		t.Fatalf("UnsubscribeChannel: %v", err)
	}
	if err := svc.UnsubscribeChannel(ctx, ch.ID, "owner"); err == nil {
		t.Fatal("owner must not unsubscribe")
	}

	// Смена username и настроек только владельцем/админом.
	if _, err := svc.SetChannelUsername(ctx, ch.ID, "subscriber", "hacked"); err == nil {
		t.Fatal("non-admin must not change username")
	}
	updated, err := svc.SetChannelUsername(ctx, ch.ID, "owner", "fresh_news")
	if err != nil || updated.Username != "fresh_news" {
		t.Fatalf("SetChannelUsername: %v %+v", err, updated)
	}
	ttl, err := svc.SetChannelTTL(ctx, ch.ID, "owner", 0)
	if err != nil || ttl.DefaultTTLSeconds != 0 {
		t.Fatalf("SetChannelTTL: %v %+v", err, ttl)
	}
}
