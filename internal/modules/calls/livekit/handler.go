package livekit

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jeogram/messenger/internal/modules/calls/domain"
	callrepo "github.com/jeogram/messenger/internal/modules/calls/repository"
	"github.com/jeogram/messenger/internal/pkg/auth"
	"github.com/jeogram/messenger/internal/pkg/cache"
	"github.com/jeogram/messenger/internal/pkg/middleware"
	"github.com/jeogram/messenger/internal/pkg/response"
	"github.com/jeogram/messenger/internal/pkg/ws"
	"github.com/rs/zerolog/log"
)

// Handler exposes LiveKit-based call endpoints (1-on-1 and group audio/video).
type Handler struct {
	svc   *Service
	jwt   *auth.JWT
	redis *cache.Redis
	hub   *ws.Hub
}

// NewHandler creates the LiveKit handler.
func NewHandler(svc *Service, jwt *auth.JWT, redis *cache.Redis, hub *ws.Hub) *Handler {
	return &Handler{svc: svc, jwt: jwt, redis: redis, hub: hub}
}

// RegisterRoutes mounts LiveKit call endpoints.
func (h *Handler) RegisterRoutes(r chi.Router) {
	r.With(middleware.JWTAuth(h.jwt)).Post("/calls/livekit/start", h.Start)
	r.With(middleware.JWTAuth(h.jwt)).Post("/calls/livekit/{id}/end", h.End)
	r.With(middleware.JWTAuth(h.jwt)).Post("/calls/livekit/{id}/decline", h.End)
	r.With(middleware.JWTAuth(h.jwt)).Post("/calls/livekit/{id}/join", h.Join)
	r.With(middleware.JWTAuth(h.jwt)).Get("/calls/livekit/{id}/token", h.GetToken)
	r.With(middleware.JWTAuth(h.jwt)).Get("/calls/livekit/{id}/participants", h.ListParticipants)
	r.With(middleware.JWTAuth(h.jwt)).Post("/calls/livekit/{id}/record/start", h.StartRecording)
	r.With(middleware.JWTAuth(h.jwt)).Post("/calls/livekit/{id}/record/stop", h.StopRecording)
	r.With(middleware.JWTAuth(h.jwt)).Get("/calls/livekit/{id}/recording", h.GetRecording)
	r.With(middleware.JWTAuth(h.jwt)).Get("/calls/livekit/rooms", h.ListRooms)
	r.With(middleware.JWTAuth(h.jwt)).Post("/calls/livekit/{id}/mute", h.Mute)
	r.With(middleware.JWTAuth(h.jwt)).Get("/calls/livekit/ice-servers", h.ICEServers)
}

type startCallRequest struct {
	ChatID string `json:"chat_id" validate:"required"`
	Type   string `json:"type" validate:"required,oneof=audio video"`
	Group  bool   `json:"group,omitempty"`
}

// Start creates a LiveKit room and initiates a call.
// @Summary Начать звонок через LiveKit
// @Tags calls
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body startCallRequest true "чат, тип и групповой режим"
// @Success 201 {object} response.APIResponse
// @Router /calls/livekit/start [post]
func (h *Handler) Start(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	var req startCallRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if req.Type != "audio" && req.Type != "video" {
		req.Type = "audio"
	}
	call, roomName, err := h.svc.CreateCallWithLiveKit(r.Context(), userID, req.ChatID, domain.CallType(req.Type), req.Group)
	if err != nil {
		if errors.Is(err, domain.ErrForbidden) {
			response.WriteError(w, http.StatusForbidden, "forbidden", err.Error())
			return
		}
		if errors.Is(err, ErrLiveKitUnavailable) {
			response.WriteError(w, http.StatusBadGateway, "livekit_unavailable", err.Error())
			return
		}
		response.WriteError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if h.redis != nil {
		data, _ := json.Marshal(call)
		_ = h.redis.Set(r.Context(), "call:"+call.ID, string(data), 24*time.Hour)
	}
	if h.svc.broadcaster == nil {
		h.broadcastToChat(r.Context(), call.ChatID, "call.started", map[string]interface{}{
			"call":         call,
			"call_id":      call.ID,
			"chat_id":      call.ChatID,
			"initiator":    call.Initiator,
			"initiator_id": call.Initiator,
			"room_name":    roomName,
		})
	}
	response.WriteCreated(w, map[string]interface{}{"call": call, "room_name": roomName, "client_url": h.svc.ClientURL()})
}

// End terminates a LiveKit call and cleans up the room.
// @Summary Завершить звонок LiveKit
// @Tags calls
// @Produce json
// @Security BearerAuth
// @Param id path string true "id звонка"
// @Success 200 {object} response.APIResponse
// @Router /calls/livekit/{id}/end [post]
func (h *Handler) End(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	id := chi.URLParam(r, "id")
	call, err := h.svc.EndCallDetails(r.Context(), id, userID)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrForbidden):
			response.WriteError(w, http.StatusForbidden, "forbidden", err.Error())
		case errors.Is(err, callrepo.ErrCallNotFound):
			response.WriteError(w, http.StatusNotFound, "not_found", "call not found")
		default:
			response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		}
		return
	}
	if h.redis != nil {
		_ = h.redis.Del(r.Context(), "call:"+id)
	}
	payload := map[string]interface{}{
		"id":       call.ID,
		"call_id":  call.ID,
		"chat_id":  call.ChatID,
		"status":   string(call.Status),
		"ended_by": call.EndedBy,
		"reason":   call.EndReason,
	}
	if call.EndedAt != nil {
		payload["ended_at"] = call.EndedAt.UTC().Format(time.RFC3339)
	}
	if h.svc.broadcaster == nil {
		h.broadcastToChat(r.Context(), call.ChatID, "call.ended", payload)
	}
	response.WriteOK(w, payload)
}

// Join adds a participant to a LiveKit group call and returns a token.
// @Summary Присоединиться к LiveKit звонку
// @Tags calls
// @Produce json
// @Security BearerAuth
// @Param id path string true "id звонка"
// @Success 200 {object} response.APIResponse
// @Router /calls/livekit/{id}/join [post]
func (h *Handler) Join(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	id := chi.URLParam(r, "id")
	token, roomName, err := h.svc.JoinRoom(r.Context(), id, userID)
	if err != nil {
		writeJoinError(w, err)
		return
	}
	if h.redis != nil {
		_ = h.redis.Set(r.Context(), "call:"+id+":participant:"+userID, "joined", 30*time.Minute)
	}
	response.WriteOK(w, map[string]interface{}{
		"status":     "joined",
		"token":      token,
		"room_name":  roomName,
		"client_url": h.svc.ClientURL(),
	})
}

// GetToken returns a LiveKit access token for joining a room.
// @Summary Получить токен для входа в комнату LiveKit
// @Tags calls
// @Produce json
// @Security BearerAuth
// @Param id path string true "id звонка"
// @Success 200 {object} response.APIResponse
// @Router /calls/livekit/{id}/token [get]
func (h *Handler) GetToken(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	id := chi.URLParam(r, "id")
	token, roomName, err := h.svc.JoinRoom(r.Context(), id, userID)
	if err != nil {
		writeJoinError(w, err)
		return
	}
	response.WriteOK(w, map[string]interface{}{
		"token":      token,
		"room_name":  roomName,
		"client_url": h.svc.ClientURL(),
	})
}

// ListParticipants returns active participants in a LiveKit room.
// @Summary Участники звонка LiveKit
// @Tags calls
// @Produce json
// @Security BearerAuth
// @Param id path string true "id звонка"
// @Success 200 {object} response.APIResponse
// @Router /calls/livekit/{id}/participants [get]
func (h *Handler) ListParticipants(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	id := chi.URLParam(r, "id")
	call, err := h.svc.repo.Get(r.Context(), id)
	if err != nil {
		response.WriteError(w, http.StatusNotFound, "not_found", "call not found")
		return
	}
	ok, err := h.svc.chats.IsParticipant(r.Context(), call.ChatID, userID)
	if err != nil || !ok {
		response.WriteError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	roomName := h.svc.RoomName(id)
	participants, err := h.svc.ListParticipants(r.Context(), roomName)
	if err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	out := make([]map[string]interface{}, 0, len(participants))
	for _, p := range participants {
		out = append(out, map[string]interface{}{
			"identity":  p.Identity,
			"sid":       p.SID,
			"state":     p.State,
			"joined_at": p.JoinedAt,
			"tracks":    len(p.Tracks),
		})
	}
	response.WriteOK(w, map[string]interface{}{"call_id": id, "participants": out})
}

// StartRecording starts server-side recording of a LiveKit room.
// @Summary Запустить запись звонка (LiveKit)
// @Tags calls
// @Produce json
// @Security BearerAuth
// @Param id path string true "id звонка"
// @Success 200 {object} response.APIResponse
// @Router /calls/livekit/{id}/record/start [post]
func (h *Handler) StartRecording(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	id := chi.URLParam(r, "id")
	call, err := h.svc.repo.Get(r.Context(), id)
	if err != nil {
		response.WriteError(w, http.StatusNotFound, "not_found", "call not found")
		return
	}
	ok, err := h.svc.chats.IsParticipant(r.Context(), call.ChatID, userID)
	if err != nil || !ok {
		response.WriteError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	if call.Status != domain.CallStatusActive {
		response.WriteError(w, http.StatusConflict, "call_not_active", domain.ErrCallNotActive.Error())
		return
	}
	if err := h.svc.StartRecording(r.Context(), h.svc.RoomName(id)); err != nil {
		writeRecordingError(w, err)
		return
	}
	call.Recording = true
	_ = h.svc.repo.Update(r.Context(), call)
	response.WriteOK(w, map[string]string{"status": "recording_started"})
}

// StopRecording stops server-side recording and saves the URL.
// @Summary Остановить запись звонка (LiveKit)
// @Tags calls
// @Produce json
// @Security BearerAuth
// @Param id path string true "id звонка"
// @Success 200 {object} response.APIResponse
// @Router /calls/livekit/{id}/record/stop [post]
func (h *Handler) StopRecording(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	id := chi.URLParam(r, "id")
	call, err := h.svc.repo.Get(r.Context(), id)
	if err != nil {
		response.WriteError(w, http.StatusNotFound, "not_found", "call not found")
		return
	}
	ok, err := h.svc.chats.IsParticipant(r.Context(), call.ChatID, userID)
	if err != nil || !ok {
		response.WriteError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	if call.Status != domain.CallStatusActive {
		response.WriteError(w, http.StatusConflict, "call_not_active", domain.ErrCallNotActive.Error())
		return
	}
	url, err := h.svc.StopRecording(r.Context(), h.svc.RoomName(id))
	if err != nil {
		writeRecordingError(w, err)
		return
	}
	now := time.Now()
	call.Recording = false
	call.RecordingURL = url
	call.RecordedAt = &now
	_ = h.svc.repo.Update(r.Context(), call)
	if h.redis != nil {
		_ = h.redis.Set(r.Context(), "recording:"+id, url, 7*24*time.Hour)
	}
	response.WriteOK(w, map[string]interface{}{"status": "recording_stopped", "recording_url": url})
}

// GetRecording returns the recording URL for a call.
// @Summary Получить ссылку на запись звонка
// @Tags calls
// @Produce json
// @Security BearerAuth
// @Param id path string true "id звонка"
// @Success 200 {object} response.APIResponse
// @Router /calls/livekit/{id}/recording [get]
func (h *Handler) GetRecording(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	id := chi.URLParam(r, "id")
	call, err := h.svc.repo.Get(r.Context(), id)
	if err != nil {
		response.WriteError(w, http.StatusNotFound, "not_found", "call not found")
		return
	}
	ok, err := h.svc.chats.IsParticipant(r.Context(), call.ChatID, userID)
	if err != nil || !ok {
		response.WriteError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	url := call.RecordingURL
	if url == "" && h.redis != nil {
		url, _, _ = h.redis.Get(r.Context(), "recording:"+id)
	}
	response.WriteOK(w, map[string]interface{}{
		"call_id":       id,
		"recording":     call.Recording,
		"recording_url": url,
		"recorded_at":   call.RecordedAt,
	})
}

// ListRooms returns all active LiveKit rooms.
// @Summary Активные комнаты LiveKit
// @Tags calls
// @Produce json
// @Security BearerAuth
// @Success 200 {object} response.APIResponse
// @Router /calls/livekit/rooms [get]
func (h *Handler) ListRooms(w http.ResponseWriter, r *http.Request) {
	if h.svc == nil || h.svc.serverURL == "" {
		response.WriteOK(w, map[string]string{"rooms": "none"})
		return
	}
	rooms, err := h.svc.ListRooms(r.Context())
	if err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	out := make([]map[string]interface{}, 0, len(rooms))
	for _, room := range rooms {
		out = append(out, map[string]interface{}{
			"name":              room.Name,
			"sid":               room.SID,
			"participant_count": room.NumParticipants,
			"active":            room.NumParticipants > 0,
			"created_at":        room.CreationTimeMs,
		})
	}
	response.WriteOK(w, map[string]interface{}{"rooms": out})
}

// Mute toggles mute for a participant in a LiveKit room.
// @Summary Мьют в LiveKit комнате
// @Tags calls
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "id звонка"
// @Param body body muteRequest true "kind и muted"
// @Success 200 {object} response.APIResponse
// @Router /calls/livekit/{id}/mute [post]
func (h *Handler) Mute(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	id := chi.URLParam(r, "id")
	var req muteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if req.Kind != "video" {
		req.Kind = "audio"
	}
	call, err := h.svc.repo.Get(r.Context(), id)
	if err != nil {
		response.WriteError(w, http.StatusNotFound, "not_found", "call not found")
		return
	}
	ok, err := h.svc.chats.IsParticipant(r.Context(), call.ChatID, userID)
	if err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	if !ok {
		response.WriteError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	if h.svc.serverURL != "" {
		if err := h.svc.MuteParticipantTracks(r.Context(), h.svc.RoomName(id), userID, req.Kind, req.Muted, req.TrackSID); err != nil {
			log.Warn().Err(err).Str("call", id).Str("user", userID).Msg("livekit mute failed")
		}
	}
	payload := map[string]interface{}{
		"call_id": id, "user_id": userID, "kind": req.Kind, "muted": req.Muted,
	}
	if h.svc.broadcaster != nil {
		h.svc.broadcastCallEvent(r.Context(), call.ChatID, "call.participant_muted", payload)
	} else {
		h.broadcastToChat(r.Context(), call.ChatID, "call.participant_muted", payload)
	}
	response.WriteOK(w, map[string]string{"status": "ok"})
}

// ICEServers returns LiveKit ICE configuration.
// @Summary STUN/TURN серверы для LiveKit звонков
// @Tags calls
// @Produce json
// @Security BearerAuth
// @Success 200 {object} response.APIResponse
// @Router /calls/livekit/ice-servers [get]
func (h *Handler) ICEServers(w http.ResponseWriter, r *http.Request) {
	servers := h.svc.ICEServers()
	response.WriteOK(w, map[string]interface{}{
		"ice_servers":       servers,
		"recording_enabled": h.svc.RecordingEnabled(),
		"client_url":        h.svc.ClientURL(),
	})
}

func (h *Handler) broadcastToChat(ctx context.Context, chatID string, eventType string, payload interface{}) {
	if h.hub == nil {
		return
	}
	participants, err := h.svc.chats.Participants(ctx, chatID)
	if err != nil {
		log.Warn().Err(err).Str("chat", chatID).Msg("livekit broadcast: participants lookup failed")
		return
	}
	h.hub.SendToUsers(participants, ws.Outbound{Type: eventType, Payload: payload})
}

type muteRequest struct {
	Kind     string `json:"kind"`
	Muted    bool   `json:"muted"`
	TrackSID string `json:"track_sid,omitempty"`
}

func writeJoinError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrForbidden):
		response.WriteError(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, callrepo.ErrCallNotFound):
		response.WriteError(w, http.StatusNotFound, "not_found", "call not found")
	case errors.Is(err, domain.ErrCallNotActive):
		response.WriteError(w, http.StatusConflict, "call_not_active", err.Error())
	default:
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
	}
}

func writeRecordingError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrEgressUnavailable) {
		response.WriteError(w, http.StatusServiceUnavailable, "recording_unavailable", err.Error())
		return
	}
	response.WriteError(w, http.StatusBadGateway, "livekit_error", err.Error())
}
