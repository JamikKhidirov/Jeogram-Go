package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	authrepo "github.com/jeogram/messenger/internal/modules/auth/repository"
	contactservice "github.com/jeogram/messenger/internal/modules/contact/service"
	"github.com/jeogram/messenger/internal/modules/user/domain"
	"github.com/jeogram/messenger/internal/modules/user/service"
	"github.com/jeogram/messenger/internal/pkg/auth"
	"github.com/jeogram/messenger/internal/pkg/middleware"
	"github.com/jeogram/messenger/internal/pkg/response"
	"github.com/jeogram/messenger/internal/pkg/validator"
	"github.com/jeogram/messenger/internal/pkg/ws"
)

// UserHandler exposes profile/settings/search endpoints.
type UserHandler struct {
	svc      *service.UserService
	contacts *contactservice.ContactService
	jwt      *auth.JWT
	hub      *ws.Hub
}

func NewUserHandler(svc *service.UserService, contacts *contactservice.ContactService, jwt *auth.JWT, hub *ws.Hub) *UserHandler {
	return &UserHandler{svc: svc, contacts: contacts, jwt: jwt, hub: hub}
}

// RegisterRoutes mounts user endpoints.
//
//	@Summary	Get current user's profile
//	@Tags		user
//	@Produce	json
//	@Success	200	{object}	response.APIResponse
//	@Router		/user/profile [get]
//	@Security	BearerAuth
func (h *UserHandler) RegisterRoutes(r chi.Router) {
	r.With(middleware.JWTAuth(h.jwt)).Get("/user/profile", h.GetProfile)
	r.With(middleware.JWTAuth(h.jwt)).Get("/user/me", h.GetMe)
	r.With(middleware.JWTAuth(h.jwt)).Put("/user/profile", h.UpdateProfile)
	r.With(middleware.JWTAuth(h.jwt)).Post("/user/avatar", h.UpdateAvatar)
	r.With(middleware.JWTAuth(h.jwt)).Post("/user/avatar/upload", h.UploadAvatar)
	r.With(middleware.JWTAuth(h.jwt)).Delete("/user/avatar", h.DeleteAvatar)
	r.With(middleware.JWTAuth(h.jwt)).Get("/users/{user_id}", h.GetUser)
	r.With(middleware.JWTAuth(h.jwt)).Get("/user/settings", h.GetSettings)
	r.With(middleware.JWTAuth(h.jwt)).Put("/user/settings", h.UpdateSettings)
	r.With(middleware.JWTAuth(h.jwt)).Get("/user/search", h.Search)
	r.With(middleware.JWTAuth(h.jwt)).Post("/user/block", h.Block)
	r.With(middleware.JWTAuth(h.jwt)).Delete("/user/block/{user_id}", h.Unblock)
	r.With(middleware.JWTAuth(h.jwt)).Get("/user/blocks", h.ListBlocks)
	r.With(middleware.JWTAuth(h.jwt)).Get("/user/presence", h.Presence)
	r.With(middleware.JWTAuth(h.jwt)).Delete("/user/account", h.DeleteAccount)
	r.With(middleware.JWTAuth(h.jwt)).Get("/user/export", h.Export)
	r.With(middleware.JWTAuth(h.jwt)).Get("/user/devices", h.ListDevices)
	r.With(middleware.JWTAuth(h.jwt)).Delete("/user/devices/{platform}", h.RemoveDevice)
	r.With(middleware.JWTAuth(h.jwt)).Get("/user/online", h.OnlineFriends)
	r.With(middleware.JWTAuth(h.jwt)).Post("/user/status", h.SetStatus)
}

// GetProfile возвращает профиль текущего пользователя.
// @Summary Профиль пользователя
// @Tags user
// @Produce json
// @Security BearerAuth
// @Success 200 {object} response.APIResponse
// @Router /user/profile [get]
func (h *UserHandler) GetProfile(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	u, err := h.svc.GetProfile(r.Context(), userID)
	if err != nil {
		if errors.Is(err, authrepo.ErrUserNotFound) {
			response.WriteError(w, http.StatusNotFound, "not_found", "user not found")
			return
		}
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	response.WriteOK(w, u)
}

// GetUser возвращает публичный профиль пользователя по UUID.
//
//	@Summary	Публичный профиль пользователя
//	@Tags		user
//	@Produce	json
//	@Security	BearerAuth
//	@Param		user_id	path	string	true	"UUID пользователя"
//	@Success	200		{object}	response.APIResponse
//	@Failure	404		{object}	response.APIResponse
//	@Router		/users/{user_id} [get]
func (h *UserHandler) GetUser(w http.ResponseWriter, r *http.Request) {
	target := chi.URLParam(r, "user_id")
	profile, err := h.svc.GetPublicProfile(r.Context(), target)
	if err != nil {
		if errors.Is(err, authrepo.ErrUserNotFound) {
			response.WriteError(w, http.StatusNotFound, "not_found", "user not found")
			return
		}
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	if profile.Status == "deleted" || profile.Status == "banned" {
		response.WriteError(w, http.StatusNotFound, "not_found", "user not found")
		return
	}
	response.WriteOK(w, profile)
}

// UpdateProfile обновляет профиль текущего пользователя.
// @Summary Обновить профиль
// @Tags user
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body domain.UpdateProfileRequest true "поля профиля"
// @Success 200 {object} response.APIResponse
// @Router /user/profile [put]
func (h *UserHandler) UpdateProfile(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	var req domain.UpdateProfileRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if errs := validator.ValidateStruct(&req); len(errs) > 0 {
		response.WriteError(w, http.StatusUnprocessableEntity, "validation_error", firstErr(errs))
		return
	}
	u, err := h.svc.UpdateProfile(r.Context(), userID, req)
	if err != nil {
		if errors.Is(err, authrepo.ErrUserNotFound) {
			response.WriteError(w, http.StatusNotFound, "not_found", "user not found")
			return
		}
		if errors.Is(err, authrepo.ErrDuplicateUsername) {
			response.WriteErrorField(w, http.StatusConflict, "conflict", "username already in use", "username")
			return
		}
		if errors.Is(err, authrepo.ErrDuplicateEmail) {
			response.WriteErrorField(w, http.StatusConflict, "conflict", "email already in use", "email")
			return
		}
		response.WriteError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	// profile.updated рассылается сервисом заинтересованным пользователям.
	response.WriteOK(w, u)
}

// GetMe — алиас /user/profile.
//
//	@Summary	Профиль пользователя (алиас /user/me)
//	@Tags		user
//	@Produce	json
//	@Security	BearerAuth
//	@Success	200	{object}	response.APIResponse
//	@Router		/user/me [get]
func (h *UserHandler) GetMe(w http.ResponseWriter, r *http.Request) {
	h.GetProfile(w, r)
}

// UpdateAvatar — алиас PUT /user/profile (обновление аватара/имени).
//
//	@Summary	Обновить аватар и профиль
//	@Tags		user
//	@Accept		json
//	@Produce	json
//	@Security	BearerAuth
//	@Param		body	body		domain.UpdateProfileRequest	true	"поля профиля"
//	@Success	200		{object}	response.APIResponse
//	@Router		/user/avatar [post]
func (h *UserHandler) UpdateAvatar(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/") {
		h.UploadAvatar(w, r)
		return
	}
	h.UpdateProfile(w, r)
}

// UploadAvatar загружает аватар (multipart/form-data, поле file или avatar).
//
//	@Summary	Загрузить аватар
//	@Tags		user
//	@Accept		multipart/form-data
//	@Produce	json
//	@Security	BearerAuth
//	@Param		file	formData	file	true	"файл аватара"
//	@Success	200		{object}	response.APIResponse
//	@Router		/user/avatar/upload [post]
func (h *UserHandler) UploadAvatar(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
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
	u, err := h.svc.UploadAvatar(r.Context(), userID, contentType, filename, data)
	if err != nil {
		if errors.Is(err, authrepo.ErrUserNotFound) {
			response.WriteError(w, http.StatusNotFound, "not_found", "user not found")
			return
		}
		response.WriteError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	response.WriteOK(w, u)
}

// DeleteAvatar удаляет аватар текущего пользователя.
//
//	@Summary	Удалить аватар
//	@Tags		user
//	@Produce	json
//	@Security	BearerAuth
//	@Success	200	{object}	response.APIResponse
//	@Router		/user/avatar [delete]
func (h *UserHandler) DeleteAvatar(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	u, err := h.svc.DeleteAvatar(r.Context(), userID)
	if err != nil {
		if errors.Is(err, authrepo.ErrUserNotFound) {
			response.WriteError(w, http.StatusNotFound, "not_found", "user not found")
			return
		}
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	response.WriteOK(w, u)
}

// GetSettings возвращает настройки пользователя.
// @Summary Настройки пользователя
// @Tags user
// @Produce json
// @Security BearerAuth
// @Success 200 {object} response.APIResponse
// @Router /user/settings [get]
func (h *UserHandler) GetSettings(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	s, err := h.svc.GetSettings(r.Context(), userID)
	if err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	response.WriteOK(w, s)
}

// UpdateSettings обновляет настройки пользователя.
// @Summary Обновить настройки
// @Tags user
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body domain.UpdateSettingsRequest true "настройки"
// @Success 200 {object} response.APIResponse
// @Router /user/settings [put]
func (h *UserHandler) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	var req domain.UpdateSettingsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if errs := validator.ValidateStruct(&req); len(errs) > 0 {
		response.WriteError(w, http.StatusUnprocessableEntity, "validation_error", firstErr(errs))
		return
	}
	s, err := h.svc.UpdateSettings(r.Context(), userID, req)
	if err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	response.WriteOK(w, s)
}

// Search ищет пользователей по имени/никнейму/телефону.
// @Summary Поиск пользователей
// @Tags user
// @Produce json
// @Security BearerAuth
// @Param q query string true "строка поиска"
// @Success 200 {object} response.APIResponse
// @Router /user/search [get]
func (h *UserHandler) Search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if q == "" {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "query parameter 'q' is required")
		return
	}
	limit := 20
	users, err := h.svc.Search(r.Context(), q, limit)
	if err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	response.WriteOK(w, users)
}

// Block блокирует другого пользователя.
// @Summary Заблокировать пользователя
// @Tags user
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body domain.BlockRequest true "id пользователя"
// @Success 200 {object} response.APIResponse
// @Router /user/block [post]
func (h *UserHandler) Block(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	var req domain.BlockRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json")
		return
	}
	if errs := validator.ValidateStruct(&req); len(errs) > 0 {
		response.WriteError(w, http.StatusUnprocessableEntity, "validation_error", firstErr(errs))
		return
	}
	if err := h.svc.Block(r.Context(), userID, req.UserID); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	response.WriteOK(w, map[string]string{"status": "blocked"})
}

// Unblock разблокирует пользователя.
// @Summary Разблокировать пользователя
// @Tags user
// @Produce json
// @Security BearerAuth
// @Param user_id path string true "id пользователя"
// @Success 200 {object} response.APIResponse
// @Router /user/block/{user_id} [delete]
func (h *UserHandler) Unblock(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	blockedID := chi.URLParam(r, "user_id")
	if err := h.svc.Unblock(r.Context(), userID, blockedID); err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	response.WriteOK(w, map[string]string{"status": "unblocked"})
}

// ListBlocks возвращает список заблокированных пользователей.
// @Summary Список заблокированных
// @Tags user
// @Produce json
// @Security BearerAuth
// @Success 200 {object} response.APIResponse
// @Router /user/blocks [get]
func (h *UserHandler) ListBlocks(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	blocks, err := h.svc.ListBlocks(r.Context(), userID)
	if err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	response.WriteOK(w, blocks)
}

// Presence возвращает онлайн-статус пользователей.
// @Summary Онлайн-статус пользователей
// @Tags user
// @Produce json
// @Security BearerAuth
// @Param ids query string false "список id через запятую (если пусто — все онлайн)"
// @Success 200 {object} response.APIResponse
// @Router /user/presence [get]
func (h *UserHandler) Presence(w http.ResponseWriter, r *http.Request) {
	idsParam := r.URL.Query().Get("ids")
	ids := make([]string, 0)
	if idsParam == "" {
		if h.hub != nil {
			ids = h.hub.OnlineUserIDs()
		}
	} else {
		for _, id := range strings.Split(idsParam, ",") {
			id = strings.TrimSpace(id)
			if id != "" {
				ids = append(ids, id)
			}
		}
	}
	online := map[string]bool{}
	lastSeen := map[string]*string{}
	lastSeenAlias := map[string]*string{}
	presence := h.svc.PresenceMap(r.Context(), ids)
	if presence == nil {
		for _, id := range ids {
			online[id] = h.hub != nil && h.hub.IsOnline(id)
			lastSeen[id] = nil
			lastSeenAlias[id] = nil
		}
	} else {
		for _, id := range ids {
			info := presence[id]
			online[id] = info.Online
			lastSeen[id] = info.LastSeenAt
			lastSeenAlias[id] = info.LastSeenAt
		}
	}
	if idsParam == "" {
		// Для пустого ids сохраняем прежний смысл: только онлайн-пользователи.
		response.WriteOK(w, map[string]interface{}{"online": online, "last_seen": lastSeen, "last_seen_at": lastSeenAlias})
		return
	}
	response.WriteOK(w, map[string]interface{}{"online": online, "last_seen": lastSeen, "last_seen_at": lastSeenAlias})
}

// DeleteAccount удаляет аккаунт текущего пользователя и все связанные данные.
// @Summary Удалить аккаунт
// @Tags user
// @Produce json
// @Security BearerAuth
// @Success 200 {object} response.APIResponse
// @Router /user/account [delete]
func (h *UserHandler) DeleteAccount(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	if err := h.svc.DeleteAccount(r.Context(), userID); err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	response.WriteOK(w, map[string]string{"status": "deleted"})
}

// Export возвращает выгрузку данных аккаунта (GDPR-экспорт).
// @Summary Экспорт данных аккаунта
// @Tags user
// @Produce json
// @Security BearerAuth
// @Success 200 {object} response.APIResponse
// @Router /user/export [get]
func (h *UserHandler) Export(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	data, err := h.svc.Export(r.Context(), userID)
	if err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	response.WriteOK(w, data)
}

func firstErr(errs map[string]string) string {
	for _, v := range errs {
		return v
	}
	return "validation failed"
}

// ListDevices возвращает активные устройства пользователя («Мои устройства»).
// @Summary Мои устройства
// @Tags user
// @Produce json
// @Security BearerAuth
// @Success 200 {object} response.APIResponse
// @Router /user/devices [get]
func (h *UserHandler) ListDevices(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	devices, err := h.svc.ListDevices(r.Context(), userID)
	if err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	response.WriteOK(w, devices)
}

// RemoveDevice удаляет регистрацию устройства (удалённый выход с устройства).
// @Summary Удалённый выход с устройства
// @Tags user
// @Produce json
// @Security BearerAuth
// @Param platform path string true "платформа устройства (ios|android|web)"
// @Success 200 {object} response.APIResponse
// @Router /user/devices/{platform} [delete]
func (h *UserHandler) RemoveDevice(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	platform := chi.URLParam(r, "platform")
	if platform == "" {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "platform required")
		return
	}
	if err := h.svc.RemoveDevice(r.Context(), userID, platform); err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	response.WriteOK(w, map[string]string{"status": "device_removed", "platform": platform})
}

// OnlineFriends возвращает подключённых контактов (онлайн/невидимка скрыта).
// @Summary Список онлайн-друзей
// @Tags user
// @Produce json
// @Security BearerAuth
// @Success 200 {object} response.APIResponse
// @Router /user/online [get]
func (h *UserHandler) OnlineFriends(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	friends, err := h.contacts.ListIDs(r.Context(), userID)
	if err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	response.WriteOK(w, h.hub.OnlineFriends(friends))
}

// SetStatus устанавливает статус присутствия (online|dnd|invisible).
// @Summary Установить статус
// @Tags user
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body userStatusRequest true "статус"
// @Success 200 {object} response.APIResponse
// @Router /user/status [post]
func (h *UserHandler) SetStatus(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	var req userStatusRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Status == "" {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "status required")
		return
	}
	switch req.Status {
	case "online", "dnd", "invisible":
		// ok
	default:
		response.WriteError(w, http.StatusBadRequest, "bad_request", "status must be online|dnd|invisible")
		return
	}
	h.hub.SetStatus(userID, req.Status)
	// Сообщаем контактам и собеседникам об изменении статуса/присутствия.
	online, lastSeen := h.svc.PresenceFor(r.Context(), userID, "")
	audience := h.svc.ProfileAudience(r.Context(), userID)
	h.hub.SendToUsers(audience, ws.Outbound{
		Type: "user.status",
		Payload: map[string]interface{}{
			"user_id":      userID,
			"status":       req.Status,
			"online":       online,
			"last_seen_at": lastSeen,
		},
	})
	response.WriteOK(w, map[string]string{"status": req.Status})
}

type userStatusRequest struct {
	Status string `json:"status"`
}
