package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jeogram/messenger/internal/config"
	chatdomain "github.com/jeogram/messenger/internal/modules/chat/domain"
	chatrepo "github.com/jeogram/messenger/internal/modules/chat/repository"
	"github.com/jeogram/messenger/internal/modules/message/domain"
	msgrepo "github.com/jeogram/messenger/internal/modules/message/repository"
	"github.com/jeogram/messenger/internal/pkg/ws"
	"github.com/jeogram/messenger/internal/testutil"
	"gorm.io/gorm"
)

func newFeatureService(t *testing.T) (*MessageService, *chatrepo.ChatRepository, *gorm.DB) {
	t.Helper()
	db := testutil.NewTestDB(t)
	chatRepo := chatrepo.NewChatRepository(db)
	msgRepo := msgrepo.NewMessageRepository(db)
	svc := NewMessageService(msgRepo, chatRepo, nil, config.KafkaConfig{}, ws.NewHub(), config.MessageConfig{}, nil, nil)
	return svc, chatRepo, db
}

func TestMessageService_DisappearingMessages(t *testing.T) {
	svc, chatRepo, db := newFeatureService(t)
	ctx := context.Background()
	chat := &chatdomain.Chat{Type: chatdomain.ChatTypePrivate, DefaultTTLSeconds: 1}
	if err := chatRepo.Create(ctx, chat, []string{"u1", "u2"}); err != nil {
		t.Fatal(err)
	}
	msg, err := svc.Send(ctx, "u1", domain.SendMessageRequest{ChatID: chat.ID, Type: "text", Text: "secret"})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if msg.TTLSeconds != 1 || msg.ExpiresAt == nil {
		t.Fatalf("expected TTL from chat default: %+v", msg)
	}
	// Принудительно истекаем сообщение.
	past := time.Now().Add(-time.Second)
	if err := db.Model(&domain.Message{}).Where("id = ?", msg.ID).Update("expires_at", past).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Get(ctx, msg.ID, "u1"); err == nil {
		t.Fatal("expired message must not be returned by Get")
	}
	n, err := svc.ExpireMessages(ctx)
	if err != nil || n != 1 {
		t.Fatalf("ExpireMessages: n=%d err=%v", n, err)
	}
	var stored domain.Message
	if err := db.Where("id = ?", msg.ID).First(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if stored.DeletedAt == nil || stored.DeletedForAllAt == nil {
		t.Fatalf("expired message not marked deleted: %+v", stored)
	}
}

func TestMessageService_Polls(t *testing.T) {
	svc, chatRepo, _ := newFeatureService(t)
	ctx := context.Background()
	chat := &chatdomain.Chat{Type: chatdomain.ChatTypeGroup}
	if err := chatRepo.Create(ctx, chat, []string{"u1", "u2", "u3"}); err != nil {
		t.Fatal(err)
	}
	msg, err := svc.CreatePoll(ctx, "u1", domain.CreatePollRequest{
		ChatID: chat.ID, Question: "Lunch?", Options: []string{"Pizza", "Sushi"}, Multiple: false,
	})
	if err != nil {
		t.Fatalf("CreatePoll: %v", err)
	}
	if msg.Type != domain.TypePoll || msg.Poll == nil || msg.Poll.ID == "" {
		t.Fatalf("unexpected poll message: %+v", msg)
	}
	pollID := msg.Poll.ID
	res, err := svc.VotePoll(ctx, pollID, "u2", 0)
	if err != nil || res.TotalVotes != 1 || len(res.VotedByMe) != 1 || res.VotedByMe[0] != 0 {
		t.Fatalf("VotePoll: %v %+v", err, res)
	}
	// Повторный голос за другой вариант заменяет предыдущий (single choice).
	res, err = svc.VotePoll(ctx, pollID, "u2", 1)
	if err != nil || res.TotalVotes != 1 || res.Options[0].Votes != 0 || res.Options[1].Votes != 1 {
		t.Fatalf("vote replace: %v %+v", err, res)
	}
	// Повторный клик по тому же варианту снимает голос.
	res, err = svc.VotePoll(ctx, pollID, "u2", 1)
	if err != nil || res.TotalVotes != 0 {
		t.Fatalf("vote toggle off: %v %+v", err, res)
	}
	// Чужой пользователь не может голосовать/смотреть.
	if _, err := svc.VotePoll(ctx, pollID, "outsider", 0); err == nil {
		t.Fatal("outsider must not vote")
	}
	byMsg, err := svc.GetPollByMessage(ctx, msg.ID, "u3")
	if err != nil || byMsg.Question != "Lunch?" {
		t.Fatalf("GetPollByMessage: %v %+v", err, byMsg)
	}
}

func TestMessageService_PollMultipleAndClosed(t *testing.T) {
	svc, chatRepo, _ := newFeatureService(t)
	ctx := context.Background()
	chat := &chatdomain.Chat{Type: chatdomain.ChatTypeGroup}
	if err := chatRepo.Create(ctx, chat, []string{"u1", "u2"}); err != nil {
		t.Fatal(err)
	}
	msg, err := svc.CreatePoll(ctx, "u1", domain.CreatePollRequest{
		ChatID: chat.ID, Question: "Pick", Options: []string{"A", "B", "C"}, Multiple: true,
		ClosesAt: time.Now().Add(-time.Minute).UTC().Format(time.RFC3339),
	})
	if err != nil {
		t.Fatalf("CreatePoll: %v", err)
	}
	if _, err := svc.VotePoll(ctx, msg.Poll.ID, "u2", 0); err == nil {
		t.Fatal("closed poll must reject votes")
	}
	msg2, err := svc.CreatePoll(ctx, "u1", domain.CreatePollRequest{
		ChatID: chat.ID, Question: "Pick2", Options: []string{"A", "B", "C"}, Multiple: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.VotePoll(ctx, msg2.Poll.ID, "u2", 0); err != nil {
		t.Fatal(err)
	}
	res, err := svc.VotePoll(ctx, msg2.Poll.ID, "u2", 2)
	if err != nil || res.TotalVotes != 2 || len(res.VotedByMe) != 2 {
		t.Fatalf("multiple vote: %v %+v", err, res)
	}
}

func TestMessageService_LinkPreviewCaching(t *testing.T) {
	svc, chatRepo, _ := newFeatureService(t)
	svc.SetLinkPreview(config.LinkPreviewConfig{Enabled: true, Timeout: 2 * time.Second, MaxBytes: 32 << 10, AllowPrivate: true})
	ctx := context.Background()
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><head><meta property="og:title" content="Hello"><meta property="og:description" content="World"></head></html>`))
	}))
	defer srv.Close()

	chat := &chatdomain.Chat{Type: chatdomain.ChatTypePrivate}
	if err := chatRepo.Create(ctx, chat, []string{"u1", "u2"}); err != nil {
		t.Fatal(err)
	}
	msg, err := svc.Send(ctx, "u1", domain.SendMessageRequest{ChatID: chat.ID, Type: "text", Text: "look " + srv.URL + "/page"})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if msg.Preview == nil || msg.Preview.Title != "Hello" {
		t.Fatalf("expected link preview on message: %+v", msg.Preview)
	}
	p2, err := svc.PreviewLink(ctx, srv.URL+"/page", false)
	if err != nil || p2.Title != "Hello" {
		t.Fatalf("PreviewLink: %v %+v", err, p2)
	}
	if hits != 1 {
		t.Fatalf("expected cached preview (1 upstream hit), got %d", hits)
	}
	// force=true обновляет кэш.
	if _, err := svc.PreviewLink(ctx, srv.URL+"/page", true); err != nil {
		t.Fatal(err)
	}
	if hits != 2 {
		t.Fatalf("expected 2 upstream hits after force, got %d", hits)
	}
}

func TestMessageService_ChannelPostingPermissions(t *testing.T) {
	svc, chatRepo, _ := newFeatureService(t)
	ctx := context.Background()
	chat := &chatdomain.Chat{Type: chatdomain.ChatTypeChannel}
	if err := chatRepo.Create(ctx, chat, []string{"owner", "sub"}); err != nil {
		t.Fatal(err)
	}
	if err := chatRepo.SetRole(ctx, chat.ID, "owner", chatdomain.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Send(ctx, "sub", domain.SendMessageRequest{ChatID: chat.ID, Type: "text", Text: "hi"}); err != ErrForbidden {
		t.Fatalf("subscriber must not post to channel, got %v", err)
	}
	if _, err := svc.Send(ctx, "owner", domain.SendMessageRequest{ChatID: chat.ID, Type: "text", Text: "hi"}); err != nil {
		t.Fatalf("owner should post: %v", err)
	}
}

func TestMessageService_SearchAndScheduled(t *testing.T) {
	svc, chatRepo, _ := newFeatureService(t)
	ctx := context.Background()
	chat := &chatdomain.Chat{Type: chatdomain.ChatTypeGroup}
	if err := chatRepo.Create(ctx, chat, []string{"u1", "u2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Send(ctx, "u1", domain.SendMessageRequest{ChatID: chat.ID, Type: "text", Text: "hello postgres search"}); err != nil {
		t.Fatal(err)
	}
	found, err := svc.SearchInChat(ctx, chat.ID, "u2", "postgres", 10)
	if err != nil || len(found) != 1 {
		t.Fatalf("SearchInChat: %v len=%d", err, len(found))
	}
	// Отложенное сообщение не публикуется сразу, затем публикуется воркером.
	schedAt := time.Now().Add(50 * time.Millisecond).UTC().Format(time.RFC3339Nano)
	sched, err := svc.Send(ctx, "u1", domain.SendMessageRequest{ChatID: chat.ID, Type: "text", Text: "later", ScheduledAt: schedAt})
	if err != nil {
		t.Fatalf("scheduled Send: %v", err)
	}
	if sched.Status != domain.StatusScheduled {
		t.Fatalf("expected scheduled status, got %s", sched.Status)
	}
	time.Sleep(120 * time.Millisecond)
	n, err := svc.PublishDueScheduled(ctx)
	if err != nil || n != 1 {
		t.Fatalf("PublishDueScheduled: n=%d err=%v", n, err)
	}
}
