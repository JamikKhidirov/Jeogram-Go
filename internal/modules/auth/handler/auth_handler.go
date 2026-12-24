package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jeogram/messenger/internal/modules/auth/domain"
	"github.com/jeogram/messenger/internal/modules/auth/repository"
	"github.com/jeogram/messenger/internal/modules/auth/service"
	"github.com/jeogram/messenger/internal/pkg/auth"
	"github.com/jeogram/messenger/internal/pkg/middleware"
	"github.com/jeogram/messenger/internal/pkg/response"
	"github.com/jeogram/messenger/internal/pkg/validator"
)

// AuthHandler exposes HTTP endpoints for authentication.
type AuthHandler struct {
	svc *service.AuthService
	jwt *auth.JWT
}

func NewAuthHandler(svc *service.AuthService, jwt *auth.JWT) *AuthHandler {
	return &AuthHandler{svc: svc, jwt: jwt}
}

// RegisterRoutes mounts auth endpoints on the given router.
//
//	@Summary	Register a new account
//	@Tags		auth
//	@Accept		json
//	@Produce	json
//	@Param		body	body	domain.RegisterRequest	true	"registration payload"
//	@Success	201	{object}	response.APIResponse
//	@Router		/auth/register [post]
func (h *AuthHandler) RegisterRoutes(r chi.Router) {
	r.Post("/auth/register", h.Register)
	r.Post("/auth/login", h.Login)
	r.Post("/auth/refresh", h.Refresh)
	r.Post("/auth/request-otp", h.RequestOTP)
	r.Post("/auth/verify-otp", h.VerifyOTP)
	r.With(middleware.JWTAuth(h.jwt)).Post("/auth/logout", h.Logout)
	r.With(middleware.JWTAuth(h.jwt)).Post("/auth/logout-all", h.LogoutAll)
	r.With(middleware.JWTAuth(h.jwt)).Get("/auth/sessions", h.Sessions)
	r.With(middleware.JWTAuth(h.jwt)).Get("/auth/me", h.Me)
	r.With(middleware.JWTAuth(h.jwt)).Post("/auth/verify-email", h.VerifyEmail)
	r.With(middleware.JWTAuth(h.jwt)).Post("/auth/resend-verification", h.ResendVerification)
	r.Post("/auth/forgot-password", h.ForgotPassword)
	r.Post("/auth/reset-password", h.ResetPassword)
	r.Get("/auth/verify-email/confirm", h.ConfirmEmailLink)
	r.With(middleware.JWTAuth(h.jwt)).Post("/auth/change-password", h.ChangePassword)
	r.With(middleware.JWTAuth(h.jwt)).Post("/auth/change-email/request", h.RequestEmailChange)
	r.With(middleware.JWTAuth(h.jwt)).Post("/auth/change-email", h.ChangeEmail)
	r.With(middleware.JWTAuth(h.jwt)).Post("/auth/change-phone/request", h.RequestPhoneChange)
	r.With(middleware.JWTAuth(h.jwt)).Post("/auth/change-phone", h.ChangePhone)
	r.With(middleware.JWTAuth(h.jwt)).Post("/auth/2fa/enable", h.Enable2FA)
	r.With(middleware.JWTAuth(h.jwt)).Post("/auth/2fa/disable", h.Disable2FA)
	r.Post("/auth/2fa/verify", h.Verify2FA)
}

func (h *AuthHandler) Register(w http.ResponseWriter, r *http.Request) {
	var req domain.RegisterRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json body")
		return
	}
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	req.Username = strings.TrimSpace(req.Username)
	req.Phone = strings.TrimSpace(req.Phone)
	if errs := validator.ValidateStruct(&req); len(errs) > 0 {
		response.WriteError(w, http.StatusUnprocessableEntity, "validation_error", firstErr(errs))
		return
	}
	res, err := h.svc.Register(r.Context(), req)
	if err != nil {
		handleAuthError(w, err)
		return
	}
	response.WriteCreated(w, res)
}

// Login аутентифицирует пользователя по email и паролю.
// @Summary Вход в систему
// @Tags auth
// @Accept json
// @Produce json
// @Param body body domain.LoginRequest true "учётные данные"
// @Success 200 {object} response.APIResponse
// @Router /auth/login [post]
func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	var req domain.LoginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json body")
		return
	}
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	if errs := validator.ValidateStruct(&req); len(errs) > 0 {
		response.WriteError(w, http.StatusUnprocessableEntity, "validation_error", firstErr(errs))
		return
	}
	res, challenge, err := h.svc.Login(r.Context(), req)
	if err != nil {
		handleAuthError(w, err)
		return
	}
	if challenge != nil && challenge.Required {
		response.WriteOK(w, challenge)
		return
	}
	response.WriteOK(w, res)
}

// Refresh обновляет пару токенов по refresh-токену.
// @Summary Обновление токена
// @Tags auth
// @Accept json
// @Produce json
// @Param body body domain.RefreshRequest true "refresh-токен"
// @Success 200 {object} response.APIResponse
// @Router /auth/refresh [post]
func (h *AuthHandler) Refresh(w http.ResponseWriter, r *http.Request) {
	var req domain.RefreshRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json body")
		return
	}
	res, err := h.svc.Refresh(r.Context(), req.RefreshToken)
	if err != nil {
		handleAuthError(w, err)
		return
	}
	response.WriteOK(w, res)
}

// Logout выход из системы (отзыв refresh-токена).
// @Summary Выход
// @Tags auth
// @Produce json
// @Security BearerAuth
// @Success 200 {object} response.APIResponse
// @Router /auth/logout [post]
func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	if err := h.svc.Logout(r.Context(), userID); err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", "could not logout")
		return
	}
	response.WriteOK(w, map[string]string{"status": "logged_out"})
}

// LogoutAll выход из всех устройств (отзыв всех сессий).
// @Summary Выход со всех устройств
// @Tags auth
// @Produce json
// @Security BearerAuth
// @Success 200 {object} response.APIResponse
// @Router /auth/logout-all [post]
func (h *AuthHandler) LogoutAll(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	if err := h.svc.LogoutAll(r.Context(), userID); err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", "could not logout all")
		return
	}
	response.WriteOK(w, map[string]string{"status": "logged_out_all"})
}

// Sessions возвращает историю входов пользователя (устройства, IP, время).
// @Summary История входов
// @Tags auth
// @Produce json
// @Security BearerAuth
// @Success 200 {object} response.APIResponse
// @Router /auth/sessions [get]
func (h *AuthHandler) Sessions(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	tokens, err := h.svc.Sessions(r.Context(), userID)
	if err != nil {
		response.WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	response.WriteOK(w, tokens)
}

// Me возвращает профиль текущего пользователя.
// @Summary Профиль текущего пользователя
// @Tags auth
// @Produce json
// @Security BearerAuth
// @Success 200 {object} response.APIResponse
// @Router /auth/me [get]
func (h *AuthHandler) Me(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	u, err := h.svc.Me(r.Context(), userID)
	if err != nil {
		handleAuthError(w, err)
		return
	}
	response.WriteOK(w, u)
}

// VerifyEmail подтверждает email по коду из письма.
// @Summary Подтверждение email кодом
// @Tags auth
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body verifyEmailRequest true "код"
// @Success 200 {object} response.APIResponse
// @Router /auth/verify-email [post]
func (h *AuthHandler) VerifyEmail(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	var req verifyEmailRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Code == "" {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "code required")
		return
	}
	if err := h.svc.VerifyEmail(r.Context(), userID, req.Code); err != nil {
		handleAuthError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "email_verified"})
}

type verifyEmailRequest struct {
	Code string `json:"code"`
}

// ConfirmEmailLink подтверждает email по ссылке из письма и возвращает
// локализованную HTML-страницу с результатом.
// @Summary Подтверждение email по ссылке из письма
// @Tags auth
// @Produce html
// @Param token query string true "токен из письма"
// @Success 200 {string} string "HTML-страница"
// @Router /auth/verify-email/confirm [get]
func (h *AuthHandler) ConfirmEmailLink(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	locale := "ru"
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Accept-Language")), "en") {
		locale = "en"
	}
	if _, err := h.svc.VerifyEmailByToken(r.Context(), token); err != nil {
		renderConfirmPage(w, locale, false)
		return
	}
	renderConfirmPage(w, locale, true)
}

func renderConfirmPage(w http.ResponseWriter, locale string, ok bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	title, heading, text, linkLabel := "Email подтверждён", "Email подтверждён", "Ваш адрес электронной почты успешно подтверждён. Теперь можно вернуться в приложение Jeogram.", "Открыть Jeogram"
	if !ok {
		title, heading, text = "Ссылка недействительна", "Ссылка недействительна", "Ссылка подтверждения недействительна или истекла. Запросите новое письмо в приложении Jeogram."
	}
	if locale == "en" {
		title, heading, text, linkLabel = "Email confirmed", "Email confirmed", "Your email address has been successfully confirmed. You can now return to the Jeogram app.", "Open Jeogram"
		if !ok {
			title, heading, text = "Invalid link", "Invalid link", "This confirmation link is invalid or has expired. Request a new email in the Jeogram app."
		}
	}
	icon := "✓"
	accent := "#16a34a"
	if !ok {
		icon = "!"
		accent = "#dc2626"
	}
	page := fmt.Sprintf(`<!DOCTYPE html><html lang="%s"><head><meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s</title></head>
<body style="margin:0;padding:0;background:#f3f5f9;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Arial,sans-serif;color:#1f2937;">
<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="min-height:100vh;background:#f3f5f9;"><tr><td align="center" style="padding:32px 16px;">
<table role="presentation" cellpadding="0" cellspacing="0" style="max-width:480px;width:100%%;background:#fff;border-radius:16px;overflow:hidden;box-shadow:0 8px 30px rgba(15,23,42,.08);">
<tr><td style="background:linear-gradient(135deg,#2563eb,#7c3aed);padding:24px 28px;color:#fff;font-size:22px;font-weight:700;">Jeogram</td></tr>
<tr><td style="padding:32px 28px;text-align:center;">
<div style="width:64px;height:64px;line-height:64px;border-radius:50%%;margin:0 auto 18px;background:%s;color:#fff;font-size:32px;font-weight:700;">%s</div>
<h1 style="margin:0 0 12px;font-size:22px;color:#111827;">%s</h1>
<p style="margin:0 0 24px;font-size:15px;line-height:1.6;color:#4b5563;">%s</p>
<a href="/" style="display:inline-block;padding:12px 24px;border-radius:10px;background:#2563eb;color:#fff;text-decoration:none;font-weight:600;">%s</a>
</td></tr></table></td></tr></table></body></html>`,
		locale, html.EscapeString(title), accent, icon, html.EscapeString(heading), html.EscapeString(text), html.EscapeString(linkLabel))
	_, _ = w.Write([]byte(page))
}

// ResendVerification повторно отправляет код подтверждения email.
// @Summary Повторная отправка кода подтверждения email
// @Tags auth
// @Produce json
// @Security BearerAuth
// @Success 200 {object} response.APIResponse
// @Router /auth/resend-verification [post]
func (h *AuthHandler) ResendVerification(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	if err := h.svc.ResendVerification(r.Context(), userID); err != nil {
		handleAuthError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "code_sent"})
}

type otpRequest struct {
	Phone string `json:"phone"`
}

// RequestOTP запрашивает OTP-код для входа по номеру телефона.
// @Summary Запросить OTP-код (вход по телефону)
// @Tags auth
// @Accept json
// @Produce json
// @Param body body otpRequest true "номер телефона"
// @Success 200 {object} response.APIResponse
// @Router /auth/request-otp [post]
func (h *AuthHandler) RequestOTP(w http.ResponseWriter, r *http.Request) {
	var req otpRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Phone == "" {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "phone required")
		return
	}
	if err := h.svc.RequestPhoneOTP(r.Context(), req.Phone); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	response.WriteOK(w, map[string]string{"status": "otp_sent", "phone": req.Phone})
}

type verifyOTPRequest struct {
	Phone string `json:"phone"`
	Code  string `json:"code"`
}

// VerifyOTP выполняет вход по номеру телефона и OTP-коду.
// @Summary Вход по телефону и OTP-коду
// @Tags auth
// @Accept json
// @Produce json
// @Param body body verifyOTPRequest true "номер и код"
// @Success 200 {object} response.APIResponse
// @Router /auth/verify-otp [post]
func (h *AuthHandler) VerifyOTP(w http.ResponseWriter, r *http.Request) {
	var req verifyOTPRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Phone == "" || req.Code == "" {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "phone and code required")
		return
	}
	res, err := h.svc.LoginPhone(r.Context(), req.Phone, req.Code)
	if err != nil {
		handleAuthError(w, err)
		return
	}
	response.WriteOK(w, res)
}

type forgotPasswordRequest struct {
	Email string `json:"email"`
}

// ForgotPassword отправляет код сброса пароля на email.
// @Summary Запросить сброс пароля (код на email)
// @Tags auth
// @Accept json
// @Produce json
// @Param body body forgotPasswordRequest true "email"
// @Success 200 {object} response.APIResponse
// @Router /auth/forgot-password [post]
func (h *AuthHandler) ForgotPassword(w http.ResponseWriter, r *http.Request) {
	var req forgotPasswordRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json body")
		return
	}
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	if req.Email == "" {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "email required")
		return
	}
	_ = h.svc.ForgotPassword(r.Context(), req.Email)
	// Всегда возвращаем успех, чтобы не раскрывать наличие аккаунта.
	response.WriteOK(w, map[string]string{"status": "if_email_exists_code_sent"})
}

type resetPasswordRequest struct {
	Email    string `json:"email"`
	Code     string `json:"code"`
	Password string `json:"password"`
}

// ResetPassword меняет пароль по email + коду.
// @Summary Сброс пароля по коду
// @Tags auth
// @Accept json
// @Produce json
// @Param body body resetPasswordRequest true "email, code, новый пароль"
// @Success 200 {object} response.APIResponse
// @Router /auth/reset-password [post]
func (h *AuthHandler) ResetPassword(w http.ResponseWriter, r *http.Request) {
	var req resetPasswordRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json body")
		return
	}
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	req.Code = strings.TrimSpace(req.Code)
	if req.Email == "" || req.Code == "" || req.Password == "" {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "email, code and password required")
		return
	}
	if err := h.svc.ResetPassword(r.Context(), req.Email, req.Code, req.Password); err != nil {
		handleAuthError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "password_reset"})
}

type changePasswordRequest struct {
	OldPassword string `json:"old_password"`
	NewPassword string `json:"new_password"`
}

// ChangePassword меняет пароль при известном старом.
// @Summary Сменить пароль
// @Tags auth
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body changePasswordRequest true "old_password, new_password"
// @Success 200 {object} response.APIResponse
// @Router /auth/change-password [post]
func (h *AuthHandler) ChangePassword(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	var req changePasswordRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.OldPassword == "" || req.NewPassword == "" {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "old_password and new_password required")
		return
	}
	if err := h.svc.ChangePassword(r.Context(), userID, req.OldPassword, req.NewPassword); err != nil {
		handleAuthError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "password_changed"})
}

type changeEmailRequest struct {
	NewEmail string `json:"new_email"`
	Code     string `json:"code"`
}

// RequestEmailChange запрашивает смену email (код приходит на новый email).
// @Summary Запрос смены email
// @Tags auth
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body changeEmailRequest true "new_email"
// @Success 200 {object} response.APIResponse
// @Router /auth/change-email/request [post]
func (h *AuthHandler) RequestEmailChange(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	var req changeEmailRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json body")
		return
	}
	req.NewEmail = strings.ToLower(strings.TrimSpace(req.NewEmail))
	if req.NewEmail == "" {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "new_email required")
		return
	}
	if err := h.svc.RequestEmailChange(r.Context(), userID, req.NewEmail); err != nil {
		handleAuthError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "code_sent"})
}

// ChangeEmail подтверждает смену email кодом.
// @Summary Подтвердить смену email
// @Tags auth
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body changeEmailRequest true "new_email, code"
// @Success 200 {object} response.APIResponse
// @Router /auth/change-email [post]
func (h *AuthHandler) ChangeEmail(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	var req changeEmailRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "invalid json body")
		return
	}
	req.NewEmail = strings.ToLower(strings.TrimSpace(req.NewEmail))
	req.Code = strings.TrimSpace(req.Code)
	if req.NewEmail == "" || req.Code == "" {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "new_email and code required")
		return
	}
	if err := h.svc.ChangeEmail(r.Context(), userID, req.NewEmail, req.Code); err != nil {
		handleAuthError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "email_changed"})
}

type changePhoneRequest struct {
	NewPhone string `json:"new_phone"`
	Code     string `json:"code"`
}

// RequestPhoneChange запрашивает смену телефона (OTP приходит на email/лог).
// @Summary Запрос смены телефона
// @Tags auth
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body changePhoneRequest true "new_phone"
// @Success 200 {object} response.APIResponse
// @Router /auth/change-phone/request [post]
func (h *AuthHandler) RequestPhoneChange(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	var req changePhoneRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.NewPhone == "" {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "new_phone required")
		return
	}
	if err := h.svc.RequestPhoneChange(r.Context(), userID, req.NewPhone); err != nil {
		handleAuthError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "code_sent"})
}

// ChangePhone подтверждает смену телефона кодом.
// @Summary Подтвердить смену телефона
// @Tags auth
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body changePhoneRequest true "new_phone, code"
// @Success 200 {object} response.APIResponse
// @Router /auth/change-phone [post]
func (h *AuthHandler) ChangePhone(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	var req changePhoneRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.NewPhone == "" || req.Code == "" {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "new_phone and code required")
		return
	}
	if err := h.svc.ChangePhone(r.Context(), userID, req.NewPhone, req.Code); err != nil {
		handleAuthError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "phone_changed"})
}

type enable2FAResponse struct {
	Secret     string `json:"secret"`
	OTPAuthURL string `json:"otpauth_url"`
}

// Enable2FA генерирует TOTP-секрет и включает 2FA для аккаунта.
// @Summary Включить 2FA
// @Tags auth
// @Produce json
// @Security BearerAuth
// @Success 200 {object} response.APIResponse
// @Router /auth/2fa/enable [post]
func (h *AuthHandler) Enable2FA(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	secret, url, err := h.svc.Enable2FA(r.Context(), userID)
	if err != nil {
		handleAuthError(w, err)
		return
	}
	response.WriteOK(w, enable2FAResponse{Secret: secret, OTPAuthURL: url})
}

// Disable2FA выключает 2FA.
// @Summary Выключить 2FA
// @Tags auth
// @Produce json
// @Security BearerAuth
// @Success 200 {object} response.APIResponse
// @Router /auth/2fa/disable [post]
func (h *AuthHandler) Disable2FA(w http.ResponseWriter, r *http.Request) {
	userID := middleware.UserID(r)
	if err := h.svc.Disable2FA(r.Context(), userID); err != nil {
		handleAuthError(w, err)
		return
	}
	response.WriteOK(w, map[string]string{"status": "2fa_disabled"})
}

type verify2FARequest struct {
	TwoFactorToken string `json:"two_factor_token"`
	Code           string `json:"code"`
}

// Verify2FA подтверждает OTP-код, полученный после логина, и выдаёт токены.
// @Summary Подтвердить 2FA (OTP) при входе
// @Tags auth
// @Accept json
// @Produce json
// @Param body body verify2FARequest true "two_factor_token, code"
// @Success 200 {object} response.APIResponse
// @Router /auth/2fa/verify [post]
func (h *AuthHandler) Verify2FA(w http.ResponseWriter, r *http.Request) {
	var req verify2FARequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.TwoFactorToken == "" || req.Code == "" {
		response.WriteError(w, http.StatusBadRequest, "bad_request", "two_factor_token and code required")
		return
	}
	res, err := h.svc.Verify2FA(r.Context(), req.TwoFactorToken, req.Code)
	if err != nil {
		handleAuthError(w, err)
		return
	}
	response.WriteOK(w, res)
}

func handleAuthError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrInvalidCredentials):
		response.WriteError(w, http.StatusUnauthorized, "unauthorized", "invalid credentials")
	case errors.Is(err, service.ErrEmailNotVerified):
		response.WriteError(w, http.StatusForbidden, "forbidden", "email not verified")
	case errors.Is(err, repository.ErrUserNotFound):
		response.WriteError(w, http.StatusNotFound, "not_found", "user not found")
	case errors.Is(err, repository.ErrDuplicateEmail):
		response.WriteErrorField(w, http.StatusConflict, "conflict", "email already in use", "email")
	case errors.Is(err, repository.ErrDuplicateUsername):
		response.WriteErrorField(w, http.StatusConflict, "conflict", "username already in use", "username")
	case errors.Is(err, repository.ErrDuplicateBoth):
		response.WriteErrorFields(w, http.StatusConflict, "conflict", "email and username already in use", []string{"email", "username"})
	case errors.Is(err, repository.ErrDuplicate):
		response.WriteError(w, http.StatusConflict, "conflict", "email or username already in use")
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
