package service

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jeogram/messenger/internal/config"
	"github.com/jeogram/messenger/internal/modules/calls/domain"
	"github.com/jeogram/messenger/internal/modules/calls/repository"
	chatrepo "github.com/jeogram/messenger/internal/modules/chat/repository"
	"github.com/jeogram/messenger/internal/pkg/realtime"
	"github.com/jeogram/messenger/internal/pkg/webhook"
	"github.com/jeogram/messenger/internal/pkg/ws"
)

// ErrForbidden indicates the user may not act on the call.
var ErrForbidden = errors.New("forbidden")

// CallService manages call lifecycle.
type CallService struct {
	repo        *repository.CallRepository
	chats       *chatrepo.ChatRepository
	rtc         config.RTCConfig
	webhooks    *webhook.Dispatcher
	broadcaster realtime.Broadcaster

	mu    sync.Mutex
	mutes map[string]map[string]bool // callID -> (userID -> muted)
}

func NewCallService(repo *repository.CallRepository, chats *chatrepo.ChatRepository, rtc config.RTCConfig, webhooks *webhook.Dispatcher) *CallService {
	return &CallService{repo: repo, chats: chats, rtc: rtc, webhooks: webhooks}
}

// SetBroadcaster attaches a realtime broadcaster for call events.
func (s *CallService) SetBroadcaster(b realtime.Broadcaster) { s.broadcaster = b }

func (s *CallService) callStartedPayload(c *domain.Call) map[string]interface{} {
	return map[string]interface{}{
		"call":         c,
		"call_id":      c.ID,
		"chat_id":      c.ChatID,
		"initiator":    c.Initiator,
		"initiator_id": c.Initiator,
	}
}

func (s *CallService) callEndedPayload(c *domain.Call) map[string]interface{} {
	payload := map[string]interface{}{
		"call_id":  c.ID,
		"chat_id":  c.ChatID,
		"status":   string(c.Status),
		"ended_by": c.EndedBy,
		"reason":   c.EndReason,
	}
	if c.EndedAt != nil {
		payload["ended_at"] = c.EndedAt.UTC().Format(time.RFC3339)
	}
	return payload
}

func (s *CallService) broadcastCall(ctx context.Context, chatID, eventType string, payload interface{}) {
	if s.broadcaster == nil || chatID == "" {
		return
	}
	participants, err := s.chats.Participants(ctx, chatID)
	if err != nil || len(participants) == 0 {
		return
	}
	s.broadcaster.SendToUsers(participants, ws.Outbound{Type: eventType, Payload: payload})
}

// ICEServers returns the STUN/TURN configuration for WebRTC negotiation.
func (s *CallService) ICEServers() []map[string]interface{} {
	servers := make([]map[string]interface{}, 0)
	for _, srv := range s.rtc.STUNServers {
		servers = append(servers, map[string]interface{}{"urls": srv})
	}
	for _, srv := range s.rtc.TURNServers {
		servers = append(servers, map[string]interface{}{
			"urls":       srv,
			"username":   s.rtc.TURNUser,
			"credential": s.rtc.TURNPassword,
		})
	}
	if len(servers) == 0 {
		servers = append(servers, map[string]interface{}{"urls": "stun:stun.l.google.com:19302"})
	}
	return servers
}

// RecordingEnabled reports whether call recording is enabled.
func (s *CallService) RecordingEnabled() bool { return s.rtc.RecordingEnabled }

// SetRecording attaches a recording url to a call (only initiator).
func (s *CallService) SetRecording(ctx context.Context, id, userID, url string) (*domain.Call, error) {
	call, err := s.repo.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if call.Initiator != userID {
		return nil, ErrForbidden
	}
	now := time.Now()
	call.RecordingURL = url
	call.RecordedAt = &now
	if err := s.repo.Update(ctx, call); err != nil {
		return nil, err
	}
	return call, nil
}

// Start records a new call if the initiator belongs to the chat.
// mode задаёт peer-to-peer или групповой (SFU-ready) режим звонка.
func (s *CallService) Start(ctx context.Context, initiator, chatID string, callType domain.CallType, mode domain.CallMode) (*domain.Call, error) {
	ok, err := s.chats.IsParticipant(ctx, chatID, initiator)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrForbidden
	}
	if mode == "" {
		mode = domain.CallModePeer
	}
	c := &domain.Call{ChatID: chatID, Initiator: initiator, Type: callType, Mode: mode}
	if err := s.repo.Create(ctx, c); err != nil {
		return nil, err
	}
	s.broadcastCall(ctx, c.ChatID, "call.started", s.callStartedPayload(c))
	if s.webhooks != nil {
		s.webhooks.Send("call.started", map[string]interface{}{
			"call_id":   c.ID,
			"chat_id":   c.ChatID,
			"initiator": c.Initiator,
			"type":      string(c.Type),
			"mode":      string(c.Mode),
		})
	}
	return c, nil
}

// End terminates a call. Any chat participant may end/decline it; repeated
// calls are idempotent.
func (s *CallService) End(ctx context.Context, id, userID string) error {
	_, err := s.EndDetails(ctx, id, userID)
	return err
}

// EndDetails terminates or declines a call and returns its final state.
// Non-initiator participants decline (reason "declined").
func (s *CallService) EndDetails(ctx context.Context, id, userID string) (*domain.Call, error) {
	call, err := s.repo.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	ok, err := s.chats.IsParticipant(ctx, call.ChatID, userID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrForbidden
	}
	if call.Status != domain.CallStatusActive {
		return call, nil
	}
	reason := "ended"
	if userID != call.Initiator {
		reason = "declined"
	}
	if err := s.repo.Finish(ctx, id, domain.CallStatusEnded, userID, reason); err != nil {
		return nil, err
	}
	now := time.Now()
	call.Status = domain.CallStatusEnded
	call.EndedBy = userID
	call.EndReason = reason
	call.EndedAt = &now
	s.broadcastCall(ctx, call.ChatID, "call.ended", s.callEndedPayload(call))
	return call, nil
}

// Get возвращает запись звонка по id.
func (s *CallService) Get(ctx context.Context, id string) (*domain.Call, error) {
	return s.repo.Get(ctx, id)
}

// History возвращает историю звонков пользователя.
func (s *CallService) History(ctx context.Context, userID string, limit, offset int) ([]domain.Call, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	return s.repo.ListByUser(ctx, userID, limit, offset)
}

// ListActive возвращает все активные звонки (для отображения в UI).
func (s *CallService) ListActive(ctx context.Context) ([]domain.Call, error) {
	return s.repo.ListActive(ctx)
}

// ListActiveForUser returns active calls available to the given user.
func (s *CallService) ListActiveForUser(ctx context.Context, userID string) ([]domain.Call, error) {
	return s.repo.ListActiveByUser(ctx, userID)
}

// CleanupStale closes active calls older than ttl. If activeCheck reports that
// a call still has live participants (e.g. a LiveKit room), it is kept.
// Returns how many calls were closed.
func (s *CallService) CleanupStale(ctx context.Context, ttl time.Duration, activeCheck func(ctx context.Context, c domain.Call) bool) (int, error) {
	if ttl <= 0 {
		ttl = 2 * time.Minute
	}
	stale, err := s.repo.ListActiveBefore(ctx, time.Now().Add(-ttl))
	if err != nil {
		return 0, err
	}
	closed := 0
	for i := range stale {
		c := stale[i]
		if activeCheck != nil && activeCheck(ctx, c) {
			continue
		}
		status := domain.CallStatusMissed
		reason := "timeout"
		if err := s.repo.Finish(ctx, c.ID, status, "", reason); err != nil {
			continue
		}
		now := time.Now()
		c.Status = status
		c.EndReason = reason
		c.EndedAt = &now
		s.broadcastCall(ctx, c.ChatID, "call.ended", s.callEndedPayload(&c))
		closed++
	}
	return closed, nil
}

// SetMute запоминает состояние микрофона/камеры участника во время звонка.
// Возвращает ошибку, если пользователь не участвует в чате звонка.
func (s *CallService) SetMute(ctx context.Context, callID, userID, kind string, muted bool) error {
	call, err := s.repo.Get(ctx, callID)
	if err != nil {
		return err
	}
	ok, err := s.chats.IsParticipant(ctx, call.ChatID, userID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrForbidden
	}
	s.mu.Lock()
	if s.mutes == nil {
		s.mutes = make(map[string]map[string]bool)
	}
	if s.mutes[callID] == nil {
		s.mutes[callID] = make(map[string]bool)
	}
	key := userID + ":" + kind
	s.mutes[callID][key] = muted
	s.mu.Unlock()
	return nil
}

// SetRecordingState включает/выключает запись звонка (только инициатор).
func (s *CallService) SetRecordingState(ctx context.Context, callID, userID string, recording bool) (*domain.Call, error) {
	call, err := s.repo.Get(ctx, callID)
	if err != nil {
		return nil, err
	}
	if call.Initiator != userID {
		return nil, ErrForbidden
	}
	call.Recording = recording
	if err := s.repo.Update(ctx, call); err != nil {
		return nil, err
	}
	return call, nil
}

// Join добавляет участника в групповой звонок (проверка членства в чате).
func (s *CallService) Join(ctx context.Context, callID, userID string) error {
	call, err := s.repo.Get(ctx, callID)
	if err != nil {
		return err
	}
	ok, err := s.chats.IsParticipant(ctx, call.ChatID, userID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrForbidden
	}
	return nil
}
