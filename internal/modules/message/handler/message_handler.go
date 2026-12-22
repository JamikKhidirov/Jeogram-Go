package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	chatrepo "github.com/jeogram/messenger/internal/modules/chat/repository"
	"github.com/jeogram/messenger/internal/modules/message/domain"
	msgrepo "github.com/jeogram/messenger/internal/modules/message/repository"
	"github.com/jeogram/messenger/internal/modules/message/service"
	"github.com/jeogram/messenger/internal/pkg/auth"
	"github.com/jeogram/messenger/internal/pkg/middleware"
	"github.com/jeogram/messenger/internal/pkg/response"
	"github.com/jeogram/messenger/internal/pkg/validator"
)

// MessageHandler exposes message endpoints.
type MessageHandler struct {
	svc *service.MessageService
	jwt *auth.JWT
}

func NewMessageHandler(svc *service.MessageService, jwt *auth.JWT) *MessageHandler {
	return &MessageHandler{svc: svc, jwt: jwt}
}

// RegisterRoutes mounts message endpoints.
//
//	@Summary	Send a message (text/voice/image)
//	@Tags		messages
//	@Accept		json
//	@Produce	json
//	@Param		body	body	domain.SendMessageRequest	true	"message payload"
//	@Success	201	{object}	response.APIResponse
//	@Router		/messages [post]
//	@Security	BearerAuth
func (h *MessageHandler) RegisterRoutes(r chi.Router) {
	r.With(middleware.JWTAuth(h.jwt)).Post("/messages", h.Send)
	r.With(middleware.JWTAuth(h.jwt)).Post("/chats/{chat_id}/messages", h.SendInChat)
	r.With(middleware.JWTAuth(h.jwt)).Get("/messages/{id}", h.Get)
	r.With(middleware.JWTAuth(h.jwt)).Get("/chats/{chat_id}/messages", h.List)
	r.With(middleware.JWTAuth(h.jwt)).Put("/messages/{id}", h.Edit)
	r.With(middleware.JWTAuth(h.jwt)).Delete("/messages/{id}", h.Delete)
	r.With(middleware.JWTAuth(h.jwt)).Post("/chats/{chat_id}/read", h.MarkRead)
	r.With(middleware.JWTAuth(h.jwt)).Get("/chats/{chat_id}/unread", h.Unread)
	r.With(middleware.JWTAuth(h.jwt)).Post("/messages/{id}/read", h.MarkReadOne)

	// Закреплённые / медиа / очистка истории.
	r.With(middleware.JWTAuth(h.jwt)).Get("/chats/{chat_id}/pinned", h.ListPinned)
	r.With(middleware.JWTAuth(h.jwt)).Get("/chats/{chat_id}/media", h.ListMedia)
	r.With(middleware.JWTAuth(h.jwt)).Delete("/chats/{chat_id}/messages", h.ClearHistory)

	// Реакции.
	r.With(middleware.JWTAuth(h.jwt)).Post("/messages/{id}/reactions", h.React)
	r.With(middleware.JWTAuth(h.jwt)).Delete("/messages/{id}/reactions", h.Unreact)
	r.With(middleware.JWTAuth(h.jwt)).Get("/messages/{id}/reactions", h.ListReactions)

	// Закрепление.
	r.With(middleware.JWTAuth(h.jwt)).Post("/chats/{chat_id}/pin/{message_id}", h.Pin)
	r.With(middleware.JWTAuth(h.jwt)).Delete("/chats/{chat_id}/pin/{message_id}", h.Unpin)

	// Пересылка.
	r.With(middleware.JWTAuth(h.jwt)).Post("/messages/{id}/forward", h.Forward)

	// Поиск сообщений.
	r.With(middleware.JWTAuth(h.jwt)).Get("/chats/{chat_id}/messages/search", h.SearchInChat)
	r.With(middleware.JWTAuth(h.jwt)).Get("/messages/search", h.SearchGlobal)

	// Индикатор печати и записи аудио/видео.
	r.With(middleware.JWTAuth(h.jwt)).Post("/chats/{chat_id}/typing", h.Typing)
	r.With(middleware.JWTAuth(h.jwt)).Post("/chats/{chat_id}/recording", h.Recording)

	// Удаление сообщения для всех (admin/owner чата).
	r.With(middleware.JWTAuth(h.jwt)).Delete("/chats/{chat_id}/messages/{id}/admin", h.DeleteForAll)

	// Опросы.
	r.With(middleware.JWTAuth(h.jwt)).Post("/polls", h.CreatePoll)
	r.With(middleware.JWTAuth(h.jwt)).Get("/polls/{id}", h.GetPoll)
	r.With(middleware.JWTAuth(h.jwt)).Post("/polls/{id}/vote", h.VotePoll)
	r.With(middleware.JWTAuth(h.jwt)).Get("/messages/{id}/poll", h.GetPollByMessage)

	// Превью ссылок.
	r.With(middleware.JWTAuth(h.jwt)).Get("/link-preview", h.LinkPreview)
	r.With(middleware.JWTAuth(h.jwt)).Post("/link-preview", h.LinkPreviewPost)
}

// Send отправляет сообщение (текст/голос/картинка) в чат.
// @Summary Отправить сообщение
// @Tags messages
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body domain.SendMessageRequest true "message payload"
// @Success 201 {object} response.APIResponse
// @Router /messages [post]
func (h *MessageHandler) Send(w http.ResponseWriter, r *http.Request) {
	h.sendMessage(w, r, "")
}

// SendInChat отправляет сообщение в чат, указанный в пути (chat_id из URL
// имеет приоритет над телом запроса).
//
//	@Summary	Отправить сообщение в чат (chat_id в URL)
//	@Tags		messages
//	@Accept		json
//	@Produce	json
//	@Security	BearerAuth
//	@Param		chat_id	path		string						true	"id чата"
//	@Param		body	body		domain.SendMessageRequest	true	"message payload"
//	@Success	201		{object}	response.APIResponse
//	@Router		/chats/{chat_id}/messages [post]
func (h *MessageHandler) SendInChat(w http.ResponseWriter, r *http.Request) {
	h.sendMessage(w, r, chi.URLParam(r, "chat_id"))
}

func (h *MessageHandler) sendMessage(w http.ResponseWriter, r *http.Request, chatID string) {
	userID := middleware.UserID(r)
	var req domain.SendMessageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if chatID != "" {
		req.ChatID = chatID
	}
	if errs := validator.ValidateStruct(&req); len(errs) > 0 {
		response.WriteError(w, http.StatusUnprocessableEntity, "validation_error", firstErr(errs))
		return
	}
	msg, err := h.svc.Send(r.Context(), userID, req)
	if err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteCreated(w, msg)
}

// Get возвращает одно сообщение по id.
//
//	@Summary	Получить сообщение по id
//	@Tags		messages
//	@Produce	json
//	@Security	BearerAuth
//	@Param		id	path		string	true	"id сообщения"
//	@Success	200	{object}	response.APIResponse
//	@Router		/messages/{id} [get]
func (h *MessageHandler) Get(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	id := chi.URLParam(r, "id")
	msg, err := h.svc.Get(r.Context(), id, userID)
	if err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteOK(w, msg)
}

// List возвращает сообщения чата с пагинацией.
// @Summary Список сообщений чата
// @Tags messages
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Param limit query int false "лимит (по умолчанию 50)"
// @Param offset query int false "смещение"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/messages [get]
func (h *MessageHandler) List(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	msgs, err := h.svc.List(r.Context(), chatID, userID, limit, offset)
	if err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteOK(w, msgs)
}

// Edit редактирует своё сообщение.
// @Summary Редактировать сообщение
// @Tags messages
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "id сообщения"
// @Param body body domain.EditMessageRequest true "новый текст"
// @Success 200 {object} response.APIResponse
// @Router /messages/{id} [put]
func (h *MessageHandler) Edit(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	id := chi.URLParam(r, "id")
	var req domain.EditMessageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if errs := validator.ValidateStruct(&req); len(errs) > 0 {
		response.WriteError(w, http.StatusUnprocessableEntity, "validation_error", firstErr(errs))
		return
	}
	msg, err := h.svc.Edit(r.Context(), id, userID, req.Text)
	if err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteOK(w, msg)
}

// Delete удаляет своё сообщение (для себя).
// @Summary Удалить сообщение
// @Tags messages
// @Produce json
// @Security BearerAuth
// @Param id path string true "id сообщения"
// @Success 200 {object} response.APIResponse
// @Router /messages/{id} [delete]
func (h *MessageHandler) Delete(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	id := chi.URLParam(r, "id")
	if err := h.svc.Delete(r.Context(), id, userID); err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "deleted"})
}

// MarkRead отмечает сообщения прочитанными.
// @Summary Отметить прочитанным
// @Tags messages
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Param body body domain.MarkReadRequest true "id сообщений"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/read [post]
func (h *MessageHandler) MarkRead(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	var req domain.MarkReadRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if errs := validator.ValidateStruct(&req); len(errs) > 0 {
		response.WriteError(w, http.StatusUnprocessableEntity, "validation_error", firstErr(errs))
		return
	}
	updated, err := h.svc.MarkReadCount(r.Context(), chatID, userID, req.MessageIDs)
	if err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteOK(w, map[string]interface{}{"updated": updated, "status": "read"})
}

// Unread возвращает число непрочитанных сообщений в чате.
// @Summary Непрочитанные (счётчик)
// @Tags messages
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/unread [get]
func (h *MessageHandler) Unread(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	n, err := h.svc.UnreadCount(r.Context(), chatID, userID)
	if err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteOK(w, map[string]int64{"unread": n})
}

// MarkReadOne помечает одно сообщение прочитанным (отправляет receipt по WebSocket).
// @Summary Отметить сообщение прочитанным
// @Tags messages
// @Produce json
// @Security BearerAuth
// @Param id path string true "id сообщения"
// @Success 200 {object} response.APIResponse
// @Router /messages/{id}/read [post]
func (h *MessageHandler) MarkReadOne(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	messageID := chi.URLParam(r, "id")
	if err := h.svc.MarkReadOne(r.Context(), userID, messageID); err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteOK(w, map[string]interface{}{"updated": 1, "status": "read"})
}

// ListPinned возвращает закреплённые сообщения чата.
//
//	@Summary	Закреплённые сообщения чата
//	@Tags		messages
//	@Produce	json
//	@Param		chat_id	path		string	true	"id чата"
//	@Param		limit	query		int		false	"лимит"
//	@Success	200		{object}	response.APIResponse
//	@Router		/chats/{chat_id}/pinned [get]
//	@Security	BearerAuth
func (h *MessageHandler) ListPinned(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	msgs, err := h.svc.ListPinned(r.Context(), userID, chatID, limit)
	if err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteOK(w, msgs)
}

// ListMedia возвращает медиа-сообщения чата (изображения и голосовые).
//
//	@Summary	Медиа сообщения чата
//	@Tags		messages
//	@Produce	json
//	@Param		chat_id	path		string	true	"id чата"
//	@Param		limit	query		int		false	"лимит"
//	@Success	200		{object}	response.APIResponse
//	@Router		/chats/{chat_id}/media [get]
//	@Security	BearerAuth
func (h *MessageHandler) ListMedia(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	msgs, err := h.svc.ListMedia(r.Context(), userID, chatID, limit)
	if err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteOK(w, msgs)
}

// ClearHistory мягко удаляет всю историю сообщений чата.
//
//	@Summary	Очистить историю сообщений чата
//	@Tags		messages
//	@Produce	json
//	@Param		chat_id	path		string	true	"id чата"
//	@Success	200		{object}	response.APIResponse
//	@Router		/chats/{chat_id}/messages [delete]
//	@Security	BearerAuth
func (h *MessageHandler) ClearHistory(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	if err := h.svc.ClearHistory(r.Context(), userID, chatID); err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "cleared"})
}

// --- Реакции ---

// React добавляет реакцию (emoji) на сообщение.
// @Summary Реакция на сообщение
// @Tags messages
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "id сообщения"
// @Param body body domain.ReactRequest true "emoji"
// @Success 200 {object} response.APIResponse
// @Router /messages/{id}/reactions [post]
func (h *MessageHandler) React(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	id := chi.URLParam(r, "id")
	var req domain.ReactRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if errs := validator.ValidateStruct(&req); len(errs) > 0 {
		response.WriteError(w, http.StatusUnprocessableEntity, "validation_error", firstErr(errs))
		return
	}
	if err := h.svc.React(r.Context(), id, userID, req.Emoji); err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "reacted"})
}

// Unreact удаляет реакцию пользователя на сообщение.
// @Summary Убрать реакцию
// @Tags messages
// @Produce json
// @Security BearerAuth
// @Param id path string true "id сообщения"
// @Param emoji query string true "emoji"
// @Success 200 {object} response.APIResponse
// @Router /messages/{id}/reactions [delete]
func (h *MessageHandler) Unreact(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	id := chi.URLParam(r, "id")
	emoji := r.URL.Query().Get("emoji")
	if emoji == "" {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "emoji query param is required")
		return
	}
	if err := h.svc.RemoveReaction(r.Context(), id, userID, emoji); err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "removed"})
}

// ListReactions возвращает все реакции на сообщение.
// @Summary Список реакций
// @Tags messages
// @Produce json
// @Security BearerAuth
// @Param id path string true "id сообщения"
// @Success 200 {object} response.APIResponse
// @Router /messages/{id}/reactions [get]
func (h *MessageHandler) ListReactions(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	reactions, err := h.svc.ListReactions(r.Context(), id)
	if err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteOK(w, reactions)
}

// --- Закрепление ---

// Pin закрепляет сообщение в чате.
// @Summary Закрепить сообщение
// @Tags messages
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Param message_id path string true "id сообщения"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/pin/{message_id} [post]
func (h *MessageHandler) Pin(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	messageID := chi.URLParam(r, "message_id")
	if err := h.svc.Pin(r.Context(), chatID, messageID, userID); err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "pinned"})
}

// Unpin открепляет сообщение в чате.
// @Summary Открепить сообщение
// @Tags messages
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Param message_id path string true "id сообщения"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/pin/{message_id} [delete]
func (h *MessageHandler) Unpin(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	messageID := chi.URLParam(r, "message_id")
	if err := h.svc.Unpin(r.Context(), chatID, messageID, userID); err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "unpinned"})
}

// --- Пересылка ---

// Forward пересылает сообщение в другой чат.
// @Summary Переслать сообщение
// @Tags messages
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "id сообщения"
// @Param body body domain.ForwardRequest true "id целевого чата"
// @Success 201 {object} response.APIResponse
// @Router /messages/{id}/forward [post]
func (h *MessageHandler) Forward(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	id := chi.URLParam(r, "id")
	var req domain.ForwardRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if errs := validator.ValidateStruct(&req); len(errs) > 0 {
		response.WriteError(w, http.StatusUnprocessableEntity, "validation_error", firstErr(errs))
		return
	}
	msg, err := h.svc.Forward(r.Context(), id, userID, req.ChatID)
	if err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteCreated(w, msg)
}

// --- Поиск ---

// SearchInChat ищет сообщения внутри чата.
// @Summary Поиск в чате
// @Tags messages
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Param q query string true "строка поиска"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/messages/search [get]
func (h *MessageHandler) SearchInChat(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	q := r.URL.Query().Get("q")
	if q == "" {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "query parameter 'q' is required")
		return
	}
	msgs, err := h.svc.SearchInChat(r.Context(), chatID, userID, q, 50)
	if err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteOK(w, msgs)
}

// SearchGlobal ищет сообщения во всех чатах пользователя.
// @Summary Глобальный поиск сообщений
// @Tags messages
// @Produce json
// @Security BearerAuth
// @Param q query string true "строка поиска"
// @Success 200 {object} response.APIResponse
// @Router /messages/search [get]
func (h *MessageHandler) SearchGlobal(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	q := r.URL.Query().Get("q")
	if q == "" {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "query parameter 'q' is required")
		return
	}
	msgs, err := h.svc.SearchGlobal(r.Context(), userID, q, 50)
	if err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteOK(w, msgs)
}

// --- Индикатор печати ---

// Typing отправляет индикатор «печатает…» участникам чата.
// @Summary Индикатор печати
// @Tags messages
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/typing [post]
func (h *MessageHandler) Typing(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	if err := h.svc.Typing(r.Context(), chatID, userID); err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "typing"})
}

// Recording отправляет индикатор «записывает аудио/видео» участникам чата.
// @Summary Индикатор записи аудио/видео
// @Tags messages
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Param body body domain.RecordingRequest false "recording (по умолчанию true), type: audio|video (по умолчанию audio)"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/recording [post]
func (h *MessageHandler) Recording(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	req := domain.RecordingRequest{Recording: true, Type: "audio"}
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
			return
		}
	}
	if req.Type == "" {
		req.Type = "audio"
	}
	if req.Type != "audio" && req.Type != "video" {
		response.WriteError(w, http.StatusUnprocessableEntity, "validation_error", service.ErrInvalidRecordingType.Error())
		return
	}
	if err := h.svc.Recording(r.Context(), chatID, userID, req.Recording, req.Type); err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteOK(w, map[string]interface{}{
		"status":    "recording",
		"recording": req.Recording,
		"type":      req.Type,
	})
}

// DeleteForAll удаляет сообщение у всех участников (admin/owner чата).
// @Summary Удалить для всех (админ)
// @Tags messages
// @Produce json
// @Security BearerAuth
// @Param chat_id path string true "id чата"
// @Param id path string true "id сообщения"
// @Success 200 {object} response.APIResponse
// @Router /chats/{chat_id}/messages/{id}/admin [delete]
func (h *MessageHandler) DeleteForAll(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	chatID := chi.URLParam(r, "chat_id")
	id := chi.URLParam(r, "id")
	if err := h.svc.DeleteForAll(r.Context(), chatID, id, userID); err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "deleted_for_all"})
}

// --- Опросы ---

// CreatePoll создаёт опрос в чате (сообщение типа poll).
// @Summary Создать опрос
// @Tags polls
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body domain.CreatePollRequest true "опрос"
// @Success 201 {object} response.APIResponse
// @Router /polls [post]
func (h *MessageHandler) CreatePoll(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	var req domain.CreatePollRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if errs := validator.ValidateStruct(&req); len(errs) > 0 {
		response.WriteError(w, http.StatusUnprocessableEntity, "validation_error", firstErr(errs))
		return
	}
	msg, err := h.svc.CreatePoll(r.Context(), userID, req)
	if err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteCreated(w, msg)
}

// GetPoll возвращает опрос с результатами.
// @Summary Получить опрос
// @Tags polls
// @Produce json
// @Security BearerAuth
// @Param id path string true "id опроса"
// @Success 200 {object} response.APIResponse
// @Router /polls/{id} [get]
func (h *MessageHandler) GetPoll(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	res, err := h.svc.GetPoll(r.Context(), chi.URLParam(r, "id"), userID)
	if err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteOK(w, res)
}

// VotePoll голосует в опросе.
// @Summary Проголосовать в опросе
// @Tags polls
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "id опроса"
// @Param body body domain.VotePollRequest true "номер варианта"
// @Success 200 {object} response.APIResponse
// @Router /polls/{id}/vote [post]
func (h *MessageHandler) VotePoll(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	var req domain.VotePollRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	res, err := h.svc.VotePoll(r.Context(), chi.URLParam(r, "id"), userID, req.OptionIndex)
	if err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteOK(w, res)
}

// GetPollByMessage возвращает опрос, прикреплённый к сообщению.
// @Summary Опрос сообщения
// @Tags polls
// @Produce json
// @Security BearerAuth
// @Param id path string true "id сообщения"
// @Success 200 {object} response.APIResponse
// @Router /messages/{id}/poll [get]
func (h *MessageHandler) GetPollByMessage(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	res, err := h.svc.GetPollByMessage(r.Context(), chi.URLParam(r, "id"), userID)
	if err != nil {
		writeMsgError(w, err)
		return
	}
	response.WriteOK(w, res)
}

// --- Превью ссылок ---

// LinkPreview возвращает OpenGraph-превью ссылки (GET ?url=...).
// @Summary Превью ссылки
// @Tags messages
// @Produce json
// @Security BearerAuth
// @Param url query string true "ссылка"
// @Param force query bool false "обновить кэш"
// @Success 200 {object} response.APIResponse
// @Router /link-preview [get]
func (h *MessageHandler) LinkPreview(w http.ResponseWriter, r *http.Request) {
	rawURL := r.URL.Query().Get("url")
	force := r.URL.Query().Get("force") == "true" || r.URL.Query().Get("force") == "1"
	preview, err := h.svc.PreviewLink(r.Context(), rawURL, force)
	if err != nil {
		response.WriteError(w, http.StatusBadRequest, "link_preview_failed", err.Error())
		return
	}
	response.WriteOK(w, preview)
}

type linkPreviewRequest struct {
	URL   string `json:"url"`
	Force bool   `json:"force"`
}

// LinkPreviewPost возвращает OpenGraph-превью ссылки (POST {url, force}).
// @Summary Превью ссылки (POST)
// @Tags messages
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body linkPreviewRequest true "ссылка"
// @Success 200 {object} response.APIResponse
// @Router /link-preview [post]
func (h *MessageHandler) LinkPreviewPost(w http.ResponseWriter, r *http.Request) {
	var req linkPreviewRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.URL == "" {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "url is required")
		return
	}
	preview, err := h.svc.PreviewLink(r.Context(), req.URL, req.Force)
	if err != nil {
		response.WriteError(w, http.StatusBadRequest, "link_preview_failed", err.Error())
		return
	}
	response.WriteOK(w, preview)
}

func writeMsgError(w http.ResponseWriter, err error) {
	if errors.Is(err, service.ErrForbidden) {
		response.WriteError(w, http.StatusForbidden, "forbidden", err.Error())
		return
	}
	if errors.Is(err, msgrepo.ErrMessageNotFound) {
		response.WriteError(w, http.StatusNotFound, "not_found", "message not found")
		return
	}
	if errors.Is(err, chatrepo.ErrChatNotFound) {
		response.WriteError(w, http.StatusNotFound, "not_found", "chat not found")
		return
	}
	if errors.Is(err, service.ErrInvalidRecordingType) {
		response.WriteError(w, http.StatusUnprocessableEntity, "validation_error", err.Error())
		return
	}
	response.WriteError(w, http.StatusBadRequest, "bad_request", err.Error())
}

func firstErr(errs map[string]string) string {
	for _, v := range errs {
		return v
	}
	return "validation failed"
}
