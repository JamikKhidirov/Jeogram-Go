package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	authrepo "github.com/jeogram/messenger/internal/modules/auth/repository"
	"github.com/jeogram/messenger/internal/modules/chat/domain"
	chatrepo "github.com/jeogram/messenger/internal/modules/chat/repository"
	"github.com/jeogram/messenger/internal/modules/chat/service"
	"github.com/jeogram/messenger/internal/pkg/auth"
	"github.com/jeogram/messenger/internal/pkg/middleware"
	"github.com/jeogram/messenger/internal/pkg/response"
	"github.com/jeogram/messenger/internal/pkg/validator"
)

// ChatHandler exposes chat endpoints.
type ChatHandler struct {
	svc *service.ChatService
	jwt *auth.JWT
}

func NewChatHandler(svc *service.ChatService, jwt *auth.JWT) *ChatHandler {
	return &ChatHandler{svc: svc, jwt: jwt}
}

// RegisterRoutes mounts chat endpoints.
//
//	@Summary	List my chats
//	@Tags		chat
//	@Produce	json
//	@Success	200	{object}	response.APIResponse
//	@Router		/chats [get]
//	@Security	BearerAuth
func (h *ChatHandler) RegisterRoutes(r chi.Router) {
	r.With(middleware.JWTAuth(h.jwt)).Get("/chats", h.List)
	r.With(middleware.JWTAuth(h.jwt)).Post("/chats/private", h.CreatePrivate)
	r.With(middleware.JWTAuth(h.jwt)).Post("/chats/group", h.CreateGroup)
	r.With(middleware.JWTAuth(h.jwt)).Post("/chats/join", h.Join)
	r.With(middleware.JWTAuth(h.jwt)).Get("/chats/search", h.Search)
	r.With(middleware.JWTAuth(h.jwt)).Get("/chats/{chat_id}", h.Get)
	r.With(middleware.JWTAuth(h.jwt)).Put("/chats/{chat_id}", h.UpdateChat)
	r.With(middleware.JWTAuth(h.jwt)).Get("/chats/{chat_id}/members", h.Members)
	r.With(middleware.JWTAuth(h.jwt)).Post("/chats/{chat_id}/participants", h.AddParticipant)
	r.With(middleware.JWTAuth(h.jwt)).Post("/chats/{chat_id}/participants/{user_id}/promote", h.Promote)
	r.With(middleware.JWTAuth(h.jwt)).Post("/chats/{chat_id}/participants/{user_id}/demote", h.Demote)
	r.With(middleware.JWTAuth(h.jwt)).Delete("/chats/{chat_id}/participants/{user_id}", h.RemoveParticipant)
	r.With(middleware.JWTAuth(h.jwt)).Get("/chats/{chat_id}/participants", h.Participants)
	r.With(middleware.JWTAuth(h.jwt)).Post("/chats/{chat_id}/leave", h.Leave)
	r.With(middleware.JWTAuth(h.jwt)).Post("/chats/{chat_id}/e2ee/enable", h.EnableE2EE)
	r.With(middleware.JWTAuth(h.jwt)).Post("/chats/{chat_id}/mute", h.Mute)
	r.With(middleware.JWTAuth(h.jwt)).Delete("/chats/{chat_id}/mute", h.Unmute)
	r.With(middleware.JWTAuth(h.jwt)).Post("/chats/{chat_id}/pin", h.Pin)
	r.With(middleware.JWTAuth(h.jwt)).Delete("/chats/{chat_id}/pin", h.Unpin)
	r.With(middleware.JWTAuth(h.jwt)).Post("/chats/{chat_id}/unpin", h.Unpin)
	r.With(middleware.JWTAuth(h.jwt)).Post("/chats/{chat_id}/archive", h.Archive)
	r.With(middleware.JWTAuth(h.jwt)).Delete("/chats/{chat_id}/archive", h.Unarchive)
	r.With(middleware.JWTAuth(h.jwt)).Post("/chats/{chat_id}/unarchive", h.Unarchive)
	r.With(middleware.JWTAuth(h.jwt)).Get("/chats/{chat_id}/invite", h.Invite)
	r.With(middleware.JWTAuth(h.jwt)).Post("/chats/{chat_id}/transfer-owner", h.TransferOwner)
	r.With(middleware.JWTAuth(h.jwt)).Post("/chats/{chat_id}/owner", h.TransferOwner)
	r.With(middleware.JWTAuth(h.jwt)).Post("/chats/{chat_id}/avatar", h.UpdateAvatar)
	r.With(middleware.JWTAuth(h.jwt)).Post("/chats/{chat_id}/avatar/upload", h.UploadAvatar)
	r.With(middleware.JWTAuth(h.jwt)).Delete("/chats/{chat_id}/avatar", h.DeleteAvatar)
	r.With(middleware.JWTAuth(h.jwt)).Post("/channels", h.CreateChannel)
	r.With(middleware.JWTAuth(h.jwt)).Get("/channels/search", h.SearchChannels)
	r.With(middleware.JWTAuth(h.jwt)).Get("/channels/{channel_id}", h.GetChannel)
	r.With(middleware.JWTAuth(h.jwt)).Post("/channels/{channel_id}/subscribe", h.SubscribeChannel)
	r.With(middleware.JWTAuth(h.jwt)).Post("/channels/{channel_id}/unsubscribe", h.UnsubscribeChannel)
	r.With(middleware.JWTAuth(h.jwt)).Put("/channels/{channel_id}/username", h.SetChannelUsername)
	r.With(middleware.JWTAuth(h.jwt)).Put("/channels/{channel_id}/settings", h.SetChannelSettings)
}

// Search ищет чаты пользователя по названию.
// @Summary Поиск чатов
// @Tags chat
// @Produce json
// @Security BearerAuth
// @Param q query string true "строка поиска"
// @Success 200 {object} response.APIResponse
// @Router /chats/search [get]
func (h *ChatHandler) Search(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	q := r.URL.Query().Get("q")
	if q == "" {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "query parameter 'q' is required")
		return
	}
	chats, err := h.svc.SearchChats(r.Context(), userID, q, 20)
	if err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	response.WriteOK(w, chats)
}

// Leave покидает чат (удаляет пользователя из участников).
// @Summary Покинуть чат
// @Tags chat
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/leave [post]
func (h *ChatHandler) Leave(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	if err := h.svc.LeaveChat(r.Context(), userID, chatID); err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "left"})
}

// EnableE2EE включает сквозное шифрование для чата (сервер хранит только ciphertext).
// @Summary Включить E2EE для чата
// @Tags chat
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/e2ee/enable [post]
func (h *ChatHandler) EnableE2EE(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	chat, err := h.svc.EnableE2EE(r.Context(), chatID, userID)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, chat)
}

// List возвращает список чатов пользователя.
// @Summary Список моих чатов
// @Tags chat
// @Produce json
// @Security BearerAuth
// @Param archived query string false "фильтр архива: true/false"
// @Success 200 {object} response.APIResponse
// @Router /chats [get]
func (h *ChatHandler) List(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	var archived *bool
	if raw := strings.TrimSpace(r.URL.Query().Get("archived")); raw != "" {
		b, err := strconv.ParseBool(raw)
		if err != nil {
			response.WriteError(w, http.StatusBadRequest, "bad_request", "archived must be a boolean")
			return
		}
		archived = &b
	}
	chats, err := h.svc.ListChatsFiltered(r.Context(), userID, archived)
	if err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	response.WriteOK(w, chats)
}

// Get возвращает информацию о конкретном чате.
// @Summary Информация о чате
// @Tags chat
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id} [get]
func (h *ChatHandler) Get(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	chat, err := h.svc.GetChat(r.Context(), chatID, userID)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, chat)
}

// CreatePrivate создаёт приватный чат с пользователем.
// @Summary Создать приватный чат
// @Tags chat
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body domain.CreatePrivateChatRequest true "id собеседника"
// @Success 201 {object} response.APIResponse
// @Router /chats/private [post]
func (h *ChatHandler) CreatePrivate(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	var req domain.CreatePrivateChatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if errs := validator.ValidateStruct(&req); len(errs) > 0 {
		response.WriteError(w, http.StatusUnprocessableEntity, "validation_error", firstErr(errs))
		return
	}
	chat, err := h.svc.CreatePrivateChat(r.Context(), userID, req.UserID)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteCreated(w, chat)
}

// CreateGroup создаёт групповой чат.
// @Summary Создать групповой чат
// @Tags chat
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body domain.CreateGroupChatRequest true "название и участники"
// @Success 201 {object} response.APIResponse
// @Router /chats/group [post]
func (h *ChatHandler) CreateGroup(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	var req domain.CreateGroupChatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if errs := validator.ValidateStruct(&req); len(errs) > 0 {
		response.WriteError(w, http.StatusUnprocessableEntity, "validation_error", firstErr(errs))
		return
	}
	chat, err := h.svc.CreateGroupChat(r.Context(), userID, req)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteCreated(w, chat)
}

// AddParticipant добавляет участника в групповой чат (только owner/admin).
// @Summary Добавить участника
// @Tags chat
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Param body body object true "поле user_id"
// @Success 201 {object} response.APIResponse
// @Router /chats/{chat_id}/participants [post]
func (h *ChatHandler) AddParticipant(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	var body struct {
		UserID string `json:"user_id" validate:"required"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if errs := validator.ValidateStruct(&body); len(errs) > 0 {
		response.WriteError(w, http.StatusUnprocessableEntity, "validation_error", firstErr(errs))
		return
	}
	chat, err := h.svc.AddParticipant(r.Context(), chatID, body.UserID, userID)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteCreated(w, chat)
}

// Participants возвращает список id участников чата.
// @Summary Участники чата (id)
// @Tags chat
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/participants [get]
func (h *ChatHandler) Participants(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	ids, err := h.svc.Participants(r.Context(), chatID, userID)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, ids)
}

// Members возвращает подробный список участников чата (профиль + роль).
// @Summary Участники чата (подробно)
// @Tags chat
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/members [get]
func (h *ChatHandler) Members(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	members, err := h.svc.Members(r.Context(), chatID, userID)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, members)
}

type updateChatRequest struct {
	Title       *string `json:"title"`
	AvatarURL   *string `json:"avatar_url"`
	Description *string `json:"description"`
}

// UpdateChat обновляет название/аватар/описание группового чата (только owner/admin).
// @Summary Обновить чат
// @Tags chat
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Param body body object false "поля title, avatar_url, description"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id} [put]
func (h *ChatHandler) UpdateChat(w http.ResponseWriter, r *http.Request) {
	requester := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	var body updateChatRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	chat, err := h.svc.UpdateChatDetails(r.Context(), chatID, requester, body.Title, body.AvatarURL, body.Description)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, chat)
}

// UpdateAvatar обновляет аватар чата. JSON-тело работает как алиас
// обновления чата (avatar_url/title/description); multipart/form-data
// загружает файл (поле file или avatar).
// @Summary Обновить/загрузить аватар чата
// @Tags chat
// @Accept json,multipart/form-data
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/avatar [post]
func (h *ChatHandler) UpdateAvatar(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/") {
		h.UploadAvatar(w, r)
		return
	}
	requester := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	var body updateChatRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	chat, err := h.svc.UpdateChatDetails(r.Context(), chatID, requester, body.Title, body.AvatarURL, body.Description)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, chat)
}

// UploadAvatar загружает аватар чата (multipart/form-data, поле file или avatar).
// @Summary Загрузить аватар чата
// @Tags chat
// @Accept multipart/form-data
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Param file formData file true "файл аватара"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/avatar/upload [post]
func (h *ChatHandler) UploadAvatar(w http.ResponseWriter, r *http.Request) {
	requester := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid multipart form")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		file, header, err = r.FormFile("avatar")
	}
	if err != nil || file == nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "file is required")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "failed to read file")
		return
	}
	contentType := ""
	if header != nil {
		contentType = header.Header.Get("Content-Type")
	}
	if contentType == "" || contentType == "application/octet-stream" {
		contentType = http.DetectContentType(data)
	}
	filename := "avatar"
	if header != nil && header.Filename != "" {
		filename = header.Filename
	}
	chat, err := h.svc.UploadAvatar(r.Context(), chatID, requester, contentType, filename, data)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, chat)
}

// DeleteAvatar удаляет аватар чата.
// @Summary Удалить аватар чата
// @Tags chat
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/avatar [delete]
func (h *ChatHandler) DeleteAvatar(w http.ResponseWriter, r *http.Request) {
	requester := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	chat, err := h.svc.DeleteAvatar(r.Context(), chatID, requester)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, chat)
}

// Promote назначает участника администратором (только owner).
// @Summary Назначить админа
// @Tags chat
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Param user_id path string true "id участника"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/participants/{user_id}/promote [post]
func (h *ChatHandler) Promote(w http.ResponseWriter, r *http.Request) {
	requester := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	target := chi.URLParam(r, "user_id")
	if err := h.svc.Promote(r.Context(), chatID, requester, target); err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "promoted"})
}

// Demote снимает права администратора (только owner).
// @Summary Снять админа
// @Tags chat
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Param user_id path string true "id участника"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/participants/{user_id}/demote [post]
func (h *ChatHandler) Demote(w http.ResponseWriter, r *http.Request) {
	requester := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	target := chi.URLParam(r, "user_id")
	if err := h.svc.Demote(r.Context(), chatID, requester, target); err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "demoted"})
}

// RemoveParticipant удаляет участника из чата (owner/admin).
// @Summary Удалить участника
// @Tags chat
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Param user_id path string true "id участника"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/participants/{user_id} [delete]
func (h *ChatHandler) RemoveParticipant(w http.ResponseWriter, r *http.Request) {
	requester := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	target := chi.URLParam(r, "user_id")
	if err := h.svc.RemoveParticipant(r.Context(), chatID, requester, target); err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "removed"})
}

// TransferOwner передаёт владение чатом (только owner).
// @Summary Передать права владельца
// @Tags chat
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Param body body object true "поле user_id"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/transfer-owner [post]
func (h *ChatHandler) TransferOwner(w http.ResponseWriter, r *http.Request) {
	requester := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	var body struct {
		UserID     string `json:"user_id"`
		NewOwnerID string `json:"new_owner_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	target := body.UserID
	if target == "" {
		target = body.NewOwnerID
	}
	if target == "" {
		response.WriteError(w, http.StatusUnprocessableEntity, "validation_error", "user_id is required")
		return
	}
	chat, err := h.svc.TransferOwner(r.Context(), chatID, requester, target)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, chat)
}

// Pin закрепляет чат для текущего пользователя.
// @Summary Закрепить чат
// @Tags chat
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/pin [post]
func (h *ChatHandler) Pin(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	chat, err := h.svc.SetPinned(r.Context(), chatID, userID, true)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, chat)
}

// Unpin открепляет чат для текущего пользователя.
// @Summary Открепить чат
// @Tags chat
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/pin [delete]
func (h *ChatHandler) Unpin(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	chat, err := h.svc.SetPinned(r.Context(), chatID, userID, false)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, chat)
}

// Archive архивирует чат для текущего пользователя.
// @Summary Архивировать чат
// @Tags chat
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/archive [post]
func (h *ChatHandler) Archive(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	chat, err := h.svc.SetArchived(r.Context(), chatID, userID, true)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, chat)
}

// Unarchive разархивирует чат для текущего пользователя.
// @Summary Разархивировать чат
// @Tags chat
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/archive [delete]
func (h *ChatHandler) Unarchive(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	chat, err := h.svc.SetArchived(r.Context(), chatID, userID, false)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, chat)
}

// Invite возвращает код приглашения в групповой чат.
// @Summary Код приглашения чата
// @Tags chat
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/invite [get]
func (h *ChatHandler) Invite(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	code, err := h.svc.EnsureInviteCode(r.Context(), chatID, userID)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, map[string]interface{}{
		"chat_id":     chatID,
		"invite_code": code,
		"code":        code,
	})
}

// Join добавляет текущего пользователя в групповой чат по коду приглашения.
// @Summary Вступить в чат по коду
// @Tags chat
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body domain.JoinChatRequest true "код приглашения"
// @Success 200 {object} response.APIResponse
// @Router /chats/join [post]
func (h *ChatHandler) Join(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	var body struct {
		InviteCode string `json:"invite_code"`
		Code       string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	code := strings.TrimSpace(body.InviteCode)
	if code == "" {
		code = strings.TrimSpace(body.Code)
	}
	if code == "" {
		response.WriteError(w, http.StatusUnprocessableEntity, "validation_error", "invite_code is required")
		return
	}
	chat, err := h.svc.JoinByInviteCode(r.Context(), userID, code)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, chat)
}

// Mute заглушает уведомления чата для текущего пользователя.
// @Summary Заглушить уведомления чата
// @Tags chat
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/mute [post]
func (h *ChatHandler) Mute(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	if err := h.svc.MuteChat(r.Context(), userID, chatID, true); err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "muted"})
}

// Unmute возобновляет уведомления чата для текущего пользователя.
// @Summary Включить уведомления чата
// @Tags chat
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/mute [delete]
func (h *ChatHandler) Unmute(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	if err := h.svc.MuteChat(r.Context(), userID, chatID, false); err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "unmuted"})
}

// --- Каналы ---

// CreateChannel создаёт публичный канал.
// @Summary Создать канал
// @Tags channels
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body domain.CreateChannelRequest true "параметры канала"
// @Success 201 {object} response.APIResponse
// @Router /channels [post]
func (h *ChatHandler) CreateChannel(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	var req domain.CreateChannelRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if errs := validator.ValidateStruct(&req); len(errs) > 0 {
		response.WriteError(w, http.StatusUnprocessableEntity, "validation_error", firstErr(errs))
		return
	}
	chat, err := h.svc.CreateChannel(r.Context(), userID, req)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteCreated(w, chat)
}

// SearchChannels ищет публичные каналы.
// @Summary Поиск каналов
// @Tags channels
// @Produce json
// @Security BearerAuth
// @Param q query string true "название или username"
// @Success 200 {object} response.APIResponse
// @Router /channels/search [get]
func (h *ChatHandler) SearchChannels(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "query parameter 'q' is required")
		return
	}
	chats, err := h.svc.SearchChannels(r.Context(), userID, q, 20)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, chats)
}

// GetChannel возвращает публичную информацию о канале.
// @Summary Получить канал
// @Tags channels
// @Produce json
// @Security BearerAuth
// @Param channel_id path string true "id или @username канала"
// @Success 200 {object} response.APIResponse
// @Router /channels/{channel_id} [get]
func (h *ChatHandler) GetChannel(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chat, err := h.svc.GetChannel(r.Context(), chi.URLParam(r, "channel_id"), userID)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, chat)
}

// SubscribeChannel подписывает на канал.
// @Summary Подписаться на канал
// @Tags channels
// @Produce json
// @Security BearerAuth
// @Param channel_id path string true "id или @username канала"
// @Success 200 {object} response.APIResponse
// @Router /channels/{channel_id}/subscribe [post]
func (h *ChatHandler) SubscribeChannel(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chat, err := h.svc.SubscribeChannel(r.Context(), chi.URLParam(r, "channel_id"), userID)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, chat)
}

// UnsubscribeChannel отписывает от канала.
// @Summary Отписаться от канала
// @Tags channels
// @Produce json
// @Security BearerAuth
// @Param channel_id path string true "id или @username канала"
// @Success 200 {object} response.APIResponse
// @Router /channels/{channel_id}/unsubscribe [post]
func (h *ChatHandler) UnsubscribeChannel(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	if err := h.svc.UnsubscribeChannel(r.Context(), chi.URLParam(r, "channel_id"), userID); err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "unsubscribed"})
}

// SetChannelUsername меняет публичный @username канала.
// @Summary Изменить username канала
// @Tags channels
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param channel_id path string true "id канала"
// @Param body body domain.SetChannelUsernameRequest true "новый username"
// @Success 200 {object} response.APIResponse
// @Router /channels/{channel_id}/username [put]
func (h *ChatHandler) SetChannelUsername(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	var req domain.SetChannelUsernameRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if errs := validator.ValidateStruct(&req); len(errs) > 0 {
		response.WriteError(w, http.StatusUnprocessableEntity, "validation_error", firstErr(errs))
		return
	}
	chat, err := h.svc.SetChannelUsername(r.Context(), chi.URLParam(r, "channel_id"), userID, req.Username)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, chat)
}

// SetChannelSettings меняет настройки канала (TTL исчезающих сообщений).
// @Summary Настройки канала
// @Tags channels
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param channel_id path string true "id канала"
// @Param body body domain.SetChannelSettingsRequest true "настройки"
// @Success 200 {object} response.APIResponse
// @Router /channels/{channel_id}/settings [put]
func (h *ChatHandler) SetChannelSettings(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "channel_id")
	var req domain.SetChannelSettingsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	ttl := 0
	if req.DefaultTTLSeconds != nil {
		ttl = *req.DefaultTTLSeconds
	} else {
		existing, err := h.svc.GetChat(r.Context(), chatID, userID)
		if err != nil {
			writeChatError(w, err)
			return
		}
		ttl = existing.DefaultTTLSeconds
	}
	chat, err := h.svc.SetChannelTTL(r.Context(), chatID, userID, ttl)
	if err != nil {
		writeChatError(w, err)
		return
	}
	response.WriteOK(w, chat)
}

func writeChatError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrForbidden), errors.Is(err, chatrepo.ErrNotParticipant):
		response.WriteError(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, chatrepo.ErrChatNotFound):
		response.WriteError(w, http.StatusNotFound, "not_found", "chat not found")
	case errors.Is(err, authrepo.ErrUserNotFound):
		response.WriteError(w, http.StatusNotFound, "not_found", "user not found")
	default:
		response.WriteError(w, http.StatusBadRequest, "bad_request", err.Error())
	}
}

func firstErr(errs map[string]string) string {
	for _, v := range errs {
		return v
	}
	return "validation failed"
}
