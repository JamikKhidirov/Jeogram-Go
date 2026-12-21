package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	authrepo "github.com/jeogram/messenger/internal/modules/auth/repository"
	"github.com/jeogram/messenger/internal/modules/bot/domain"
	"github.com/jeogram/messenger/internal/modules/bot/repository"
	"github.com/jeogram/messenger/internal/modules/bot/service"
	"github.com/jeogram/messenger/internal/pkg/auth"
	"github.com/jeogram/messenger/internal/pkg/middleware"
	"github.com/jeogram/messenger/internal/pkg/response"
	"github.com/jeogram/messenger/internal/pkg/validator"
)

// BotHandler exposes bot management endpoints.
type BotHandler struct {
	svc *service.BotService
	jwt *auth.JWT
}

func NewBotHandler(svc *service.BotService, jwt *auth.JWT) *BotHandler {
	return &BotHandler{svc: svc, jwt: jwt}
}

// RegisterRoutes mounts bot endpoints.
func (h *BotHandler) RegisterRoutes(r chi.Router) {
	r.With(middleware.JWTAuth(h.jwt)).Post("/bots", h.Create)
	r.With(middleware.JWTAuth(h.jwt)).Get("/bots", h.List)
	r.With(middleware.JWTAuth(h.jwt)).Get("/bots/{id}", h.Get)
	r.With(middleware.JWTAuth(h.jwt)).Put("/bots/{id}", h.Update)
	r.With(middleware.JWTAuth(h.jwt)).Delete("/bots/{id}", h.Delete)
	r.With(middleware.JWTAuth(h.jwt)).Post("/bots/{id}/rotate-token", h.RotateToken)
	r.With(middleware.JWTAuth(h.jwt)).Post("/bots/{id}/token/rotate", h.RotateToken)
}

func rejectBotToken(w http.ResponseWriter, r *http.Request) bool {
	if middleware.IsBot(r) {
		response.WriteError(w, http.StatusForbidden, "forbidden", "bot tokens cannot manage bots")
		return true
	}
	return false
}

// Create создаёт бота и возвращает его токен.
// @Summary Создать бота
// @Tags bots
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body domain.CreateBotRequest true "параметры бота"
// @Success 201 {object} response.APIResponse
// @Router /bots [post]
func (h *BotHandler) Create(w http.ResponseWriter, r *http.Request) {
	if rejectBotToken(w, r) {
		return
	}
	userID := middleware.UserID(r)
	var req domain.CreateBotRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if errs := validator.ValidateStruct(&req); len(errs) > 0 {
		response.WriteError(w, http.StatusUnprocessableEntity, "validation_error", firstErr(errs))
		return
	}
	bot, err := h.svc.CreateBot(r.Context(), userID, req)
	if err != nil {
		writeBotError(w, err)
		return
	}
	response.WriteCreated(w, bot)
}

// List возвращает ботов текущего пользователя.
// @Summary Мои боты
// @Tags bots
// @Produce json
// @Security BearerAuth
// @Success 200 {object} response.APIResponse
// @Router /bots [get]
func (h *BotHandler) List(w http.ResponseWriter, r *http.Request) {
	if rejectBotToken(w, r) {
		return
	}
	bots, err := h.svc.ListBots(r.Context(), middleware.UserID(r))
	if err != nil {
		writeBotError(w, err)
		return
	}
	response.WriteOK(w, bots)
}

// Get возвращает бота.
// @Summary Получить бота
// @Tags bots
// @Produce json
// @Security BearerAuth
// @Param id path string true "id бота"
// @Success 200 {object} response.APIResponse
// @Router /bots/{id} [get]
func (h *BotHandler) Get(w http.ResponseWriter, r *http.Request) {
	if rejectBotToken(w, r) {
		return
	}
	bot, err := h.svc.GetBot(r.Context(), middleware.UserID(r), chi.URLParam(r, "id"))
	if err != nil {
		writeBotError(w, err)
		return
	}
	response.WriteOK(w, bot)
}

// Update обновляет бота.
// @Summary Обновить бота
// @Tags bots
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "id бота"
// @Param body body domain.UpdateBotRequest true "поля для обновления"
// @Success 200 {object} response.APIResponse
// @Router /bots/{id} [put]
func (h *BotHandler) Update(w http.ResponseWriter, r *http.Request) {
	if rejectBotToken(w, r) {
		return
	}
	var req domain.UpdateBotRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	bot, err := h.svc.UpdateBot(r.Context(), middleware.UserID(r), chi.URLParam(r, "id"), req)
	if err != nil {
		writeBotError(w, err)
		return
	}
	response.WriteOK(w, bot)
}

// Delete удаляет бота.
// @Summary Удалить бота
// @Tags bots
// @Produce json
// @Security BearerAuth
// @Param id path string true "id бота"
// @Success 200 {object} response.APIResponse
// @Router /bots/{id} [delete]
func (h *BotHandler) Delete(w http.ResponseWriter, r *http.Request) {
	if rejectBotToken(w, r) {
		return
	}
	if err := h.svc.DeleteBot(r.Context(), middleware.UserID(r), chi.URLParam(r, "id")); err != nil {
		writeBotError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "deleted"})
}

// RotateToken выпускает новый токен бота.
// @Summary Перевыпустить токен бота
// @Tags bots
// @Produce json
// @Security BearerAuth
// @Param id path string true "id бота"
// @Success 200 {object} response.APIResponse
// @Router /bots/{id}/rotate-token [post]
func (h *BotHandler) RotateToken(w http.ResponseWriter, r *http.Request) {
	if rejectBotToken(w, r) {
		return
	}
	bot, err := h.svc.RotateToken(r.Context(), middleware.UserID(r), chi.URLParam(r, "id"))
	if err != nil {
		writeBotError(w, err)
		return
	}
	response.WriteOK(w, bot)
}

func writeBotError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrForbidden):
		response.WriteError(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, repository.ErrBotNotFound):
		response.WriteError(w, http.StatusNotFound, "not_found", "bot not found")
	case errors.Is(err, authrepo.ErrDuplicateUsername), errors.Is(err, authrepo.ErrDuplicateEmail):
		response.WriteError(w, http.StatusConflict, "conflict", err.Error())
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
