package handler

import (
	"encoding/json"
	"net"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jeogram/messenger/internal/modules/notification/domain"
	"github.com/jeogram/messenger/internal/modules/notification/service"
	"github.com/jeogram/messenger/internal/pkg/auth"
	"github.com/jeogram/messenger/internal/pkg/middleware"
	"github.com/jeogram/messenger/internal/pkg/response"
	"github.com/jeogram/messenger/internal/pkg/validator"
)

// NotificationHandler exposes notification endpoints.
type NotificationHandler struct {
	svc *service.NotificationService
	jwt *auth.JWT
}

func NewNotificationHandler(svc *service.NotificationService, jwt *auth.JWT) *NotificationHandler {
	return &NotificationHandler{svc: svc, jwt: jwt}
}

// RegisterRoutes mounts notification endpoints.
//
//	@Summary	Register a push device token
//	@Tags		notifications
//	@Accept		json
//	@Produce	json
//	@Param		body	body	domain.RegisterDeviceRequest	true	"device token"
//	@Success	201	{object}	response.APIResponse
//	@Router		/notifications/device [post]
//	@Security	BearerAuth
func (h *NotificationHandler) RegisterRoutes(r chi.Router) {
	r.With(middleware.JWTAuth(h.jwt)).Post("/notifications/device", h.RegisterDevice)
	r.With(middleware.JWTAuth(h.jwt)).Get("/notifications", h.List)
	r.With(middleware.JWTAuth(h.jwt)).Post("/notifications/read", h.MarkRead)
	r.With(middleware.JWTAuth(h.jwt)).Get("/notifications/unread-count", h.UnreadCount)
	r.With(middleware.JWTAuth(h.jwt)).Delete("/notifications/{id}", h.DeleteOne)
	r.With(middleware.JWTAuth(h.jwt)).Delete("/notifications", h.DeleteAll)
}

// RegisterDevice регистрирует push-токен устройства.
// @Summary Регистрация устройства (push)
// @Tags notifications
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body domain.RegisterDeviceRequest true "платформа и токен"
// @Success 201 {object} response.APIResponse
// @Router /notifications/device [post]
func (h *NotificationHandler) RegisterDevice(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	var req domain.RegisterDeviceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if errs := validator.ValidateStruct(&req); len(errs) > 0 {
		response.WriteError(w, http.StatusUnprocessableEntity, "validation_error", firstErr(errs))
		return
	}
	meta := domain.DeviceMeta{
		DeviceModel: req.DeviceModel,
		OSVersion:   req.OSVersion,
		AppVersion:  req.AppVersion,
		Locale:      req.Locale,
		Timezone:    req.Timezone,
		IP:          clientIP(r),
		UserAgent:   r.UserAgent(),
	}
	if err := h.svc.RegisterDevice(r.Context(), userID, req.Platform, req.Token, meta); err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	response.WriteCreated(w, map[string]string{"status": "registered"})
}

// List возвращает ленту уведомлений пользователя.
// @Summary Лента уведомлений
// @Tags notifications
// @Produce json
// @Security BearerAuth
// @Success 200 {object} response.APIResponse
// @Router /notifications [get]
func (h *NotificationHandler) List(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	ns, err := h.svc.List(r.Context(), userID)
	if err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	response.WriteOK(w, ns)
}

// MarkRead помечает уведомления прочитанными.
// Тело необязательно: {"ids":["..."]} — отметить конкретные, без тела — все.
//
//	@Summary	Прочитать уведомления
//	@Tags		notifications
//	@Accept		json
//	@Produce	json
//	@Security	BearerAuth
//	@Param		body	body		domain.MarkReadRequest	false	"список id (необязательно)"
//	@Success	200		{object}	response.APIResponse
//	@Router		/notifications/read [post]
func (h *NotificationHandler) MarkRead(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	var req domain.MarkReadRequest
	// Тело опционально: пустое тело = отметить все уведомления.
	_ = json.NewDecoder(r.Body).Decode(&req)
	for _, id := range req.IDs {
		if _, err := uuid.Parse(id); err != nil {
			response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid notification id: "+id)
			return
		}
	}
	if err := h.svc.MarkRead(r.Context(), userID, req.IDs); err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	response.WriteOK(w, map[string]interface{}{"status": "read", "count": len(req.IDs)})
}

// UnreadCount возвращает число непрочитанных уведомлений.
// @Summary Число непрочитанных уведомлений
// @Tags notifications
// @Produce json
// @Security BearerAuth
// @Success 200 {object} response.APIResponse
// @Router /notifications/unread-count [get]
func (h *NotificationHandler) UnreadCount(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	n, err := h.svc.UnreadCount(r.Context(), userID)
	if err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	response.WriteOK(w, map[string]int64{"unread": n})
}

// DeleteOne удаляет одно уведомление.
// @Summary Удалить уведомление
// @Tags notifications
// @Produce json
// @Security BearerAuth
// @Param id path string true "id уведомления"
// @Success 200 {object} response.APIResponse
// @Router /notifications/{id} [delete]
func (h *NotificationHandler) DeleteOne(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	id := chi.URLParam(r, "id")
	if err := h.svc.DeleteOne(r.Context(), id, userID); err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	response.WriteOK(w, map[string]string{"status": "deleted"})
}

// DeleteAll удаляет все уведомления пользователя.
// @Summary Удалить все уведомления
// @Tags notifications
// @Produce json
// @Security BearerAuth
// @Success 200 {object} response.APIResponse
// @Router /notifications [delete]
func (h *NotificationHandler) DeleteAll(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	if err := h.svc.DeleteAll(r.Context(), userID); err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	response.WriteOK(w, map[string]string{"status": "all_deleted"})
}

func firstErr(errs map[string]string) string {
	for _, v := range errs {
		return v
	}
	return "validation failed"
}

// clientIP returns the best-effort client IP (respecting proxy headers).
func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if idx := indexByte(xff, ','); idx >= 0 {
			return trimSpace(xff[:idx])
		}
		return trimSpace(xff)
	}
	if xri := r.Header.Get("X-Real-IP"); xri != "" {
		return trimSpace(xri)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func indexByte(s string, b byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == b {
			return i
		}
	}
	return -1
}

func trimSpace(s string) string {
	start := 0
	for start < len(s) && (s[start] == ' ' || s[start] == '\t') {
		start++
	}
	end := len(s)
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t') {
		end--
	}
	return s[start:end]
}
