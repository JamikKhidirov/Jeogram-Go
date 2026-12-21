package mail

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"html"
	"mime"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/jeogram/messenger/internal/config"
	"github.com/rs/zerolog/log"
)

// Mailer отправляет письма (коды подтверждения, сброс пароля).
// Если SMTP не настроен (SMTP_ENABLED=false), письма не уходят, а код выводится
// в лог сервера — так можно проверить сценарий без реального почтового ящика.
type Mailer struct {
	cfg config.SMTPConfig
}

// New создаёт Mailer. При cfg.Enabled=false письма не уходят, а логируются.
func New(cfg config.SMTPConfig) *Mailer {
	return &Mailer{cfg: cfg}
}

// Send отправляет простое текстовое письмо получателю.
func (m *Mailer) Send(ctx context.Context, to, subject, body string) error {
	if !m.cfg.Enabled {
		log.Info().
			Str("to", to).
			Str("subject", subject).
			Str("body", body).
			Msg("mail (dev mode): письмо не отправлено, вывод в лог")
		return nil
	}
	return m.sendSMTP(ctx, to, subject, body)
}

// SendCode отправляет код подтверждения указанного назначения (русская
// локаль по умолчанию, без ссылки подтверждения).
func (m *Mailer) SendCode(ctx context.Context, to, code, purpose string) error {
	return m.SendCodeLocalized(ctx, to, code, purpose, "ru", "")
}

// SendCodeLocalized отправляет красивое multipart/alternative письмо
// (text/plain + text/html) на русском или английском языке. Если verifyURL
// задан, в письмо добавляется кнопка/ссылка подтверждения.
func (m *Mailer) SendCodeLocalized(ctx context.Context, to, code, purpose, locale, verifyURL string) error {
	locale = NormalizeLocale(locale)
	subject := subjectFor(locale)
	textBody, htmlBody := buildCodeEmail(locale, code, purpose, verifyURL)
	if !m.cfg.Enabled {
		log.Info().
			Str("to", to).
			Str("subject", subject).
			Str("locale", locale).
			Str("purpose", purpose).
			Str("code", code).
			Str("verify_url", verifyURL).
			Str("body", textBody).
			Msg("mail (dev mode): письмо не отправлено, вывод в лог")
		return nil
	}
	raw := m.buildMultipartMessage(to, subject, textBody, htmlBody)
	return m.sendRawSMTP(ctx, to, raw)
}

// NormalizeLocale приводит локаль к поддерживаемому виду (ru/en).
func NormalizeLocale(locale string) string {
	locale = strings.ToLower(strings.TrimSpace(locale))
	if strings.HasPrefix(locale, "en") {
		return "en"
	}
	return "ru"
}

func subjectFor(locale string) string {
	if locale == "en" {
		return "Your Jeogram verification code"
	}
	return "Код подтверждения Jeogram"
}

func purposeLabel(purpose string) string { return purposeLabelLocale(purpose, "ru") }

func purposeLabelLocale(purpose, locale string) string {
	if locale == "en" {
		switch purpose {
		case "email_verify":
			return "email verification"
		case "phone_otp":
			return "phone sign-in"
		case "password_reset":
			return "password reset"
		case "email_change":
			return "email change confirmation"
		case "phone_change":
			return "phone change confirmation"
		default:
			if purpose == "" {
				return "verification"
			}
			return purpose
		}
	}
	switch purpose {
	case "email_verify":
		return "подтверждение email"
	case "phone_otp":
		return "вход по номеру телефона"
	case "password_reset":
		return "сброс пароля"
	case "email_change":
		return "подтверждение смены email"
	case "phone_change":
		return "подтверждение смены телефона"
	default:
		if purpose == "" {
			return "подтверждение"
		}
		return purpose
	}
}

func buildCodeEmail(locale, code, purpose, verifyURL string) (textBody, htmlBody string) {
	label := purposeLabelLocale(purpose, locale)
	safeCode := html.EscapeString(code)
	safeLabel := html.EscapeString(label)
	safeURL := html.EscapeString(verifyURL)

	if locale == "en" {
		var text strings.Builder
		text.WriteString("Hello!\r\n\r\n")
		fmt.Fprintf(&text, "Your Jeogram code for %s: %s\r\n", label, code)
		text.WriteString("The code is valid for a limited time.\r\n")
		if verifyURL != "" {
			fmt.Fprintf(&text, "\r\nConfirm your email by clicking this link:\r\n%s\r\n", verifyURL)
		}
		text.WriteString("\r\nIf you did not request this code, simply ignore this email.\r\n— Jeogram\r\n")

		var b strings.Builder
		b.WriteString(`<!DOCTYPE html><html lang="en"><head><meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Jeogram</title></head>`)
		b.WriteString(`<body style="margin:0;padding:0;background:#f3f5f9;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Arial,sans-serif;color:#1f2937;">`)
		b.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#f3f5f9;padding:32px 12px;"><tr><td align="center">`)
		b.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:520px;background:#ffffff;border-radius:16px;overflow:hidden;box-shadow:0 8px 30px rgba(15,23,42,.08);">`)
		b.WriteString(`<tr><td style="background:linear-gradient(135deg,#2563eb,#7c3aed);padding:28px 32px;color:#ffffff;font-size:24px;font-weight:700;letter-spacing:.2px;">Jeogram</td></tr>`)
		b.WriteString(`<tr><td style="padding:32px;">`)
		fmt.Fprintf(&b, `<h1 style="margin:0 0 12px;font-size:22px;line-height:1.3;color:#111827;">Confirm your email</h1>`)
		fmt.Fprintf(&b, `<p style="margin:0 0 20px;font-size:15px;line-height:1.6;color:#4b5563;">Your verification code for <strong>%s</strong>:</p>`, safeLabel)
		fmt.Fprintf(&b, `<div style="margin:0 0 24px;padding:16px;text-align:center;background:#eff6ff;border:1px dashed #93c5fd;border-radius:12px;font-size:32px;font-weight:700;letter-spacing:8px;color:#1d4ed8;">%s</div>`, safeCode)
		if verifyURL != "" {
			fmt.Fprintf(&b, `<table role="presentation" cellpadding="0" cellspacing="0" style="margin:0 0 20px;"><tr><td style="border-radius:10px;background:#2563eb;"><a href="%s" style="display:inline-block;padding:14px 26px;font-size:15px;font-weight:600;color:#ffffff;text-decoration:none;border-radius:10px;">Verify email</a></td></tr></table>`, safeURL)
			fmt.Fprintf(&b, `<p style="margin:0 0 20px;font-size:13px;line-height:1.6;color:#6b7280;">Or copy this link into your browser:<br><a href="%s" style="color:#2563eb;word-break:break-all;">%s</a></p>`, safeURL, safeURL)
		}
		b.WriteString(`<p style="margin:0 0 8px;font-size:13px;line-height:1.6;color:#6b7280;">The code is valid for a limited time. If you did not request it, simply ignore this email.</p>`)
		b.WriteString(`</td></tr><tr><td style="padding:18px 32px;background:#f9fafb;font-size:12px;color:#9ca3af;text-align:center;">— Jeogram Messenger</td></tr>`)
		b.WriteString(`</table></td></tr></table></body></html>`)
		return text.String(), b.String()
	}

	var text strings.Builder
	text.WriteString("Здравствуйте!\r\n\r\n")
	fmt.Fprintf(&text, "Ваш код для «%s»: %s\r\n", label, code)
	text.WriteString("Код действует ограниченное время.\r\n")
	if verifyURL != "" {
		fmt.Fprintf(&text, "\r\nПодтвердить email по ссылке:\r\n%s\r\n", verifyURL)
	}
	text.WriteString("\r\nЕсли вы не запрашивали код, просто проигнорируйте это письмо.\r\n— Jeogram\r\n")

	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><html lang="ru"><head><meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Jeogram</title></head>`)
	b.WriteString(`<body style="margin:0;padding:0;background:#f3f5f9;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Arial,sans-serif;color:#1f2937;">`)
	b.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#f3f5f9;padding:32px 12px;"><tr><td align="center">`)
	b.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:520px;background:#ffffff;border-radius:16px;overflow:hidden;box-shadow:0 8px 30px rgba(15,23,42,.08);">`)
	b.WriteString(`<tr><td style="background:linear-gradient(135deg,#2563eb,#7c3aed);padding:28px 32px;color:#ffffff;font-size:24px;font-weight:700;letter-spacing:.2px;">Jeogram</td></tr>`)
	b.WriteString(`<tr><td style="padding:32px;">`)
	fmt.Fprintf(&b, `<h1 style="margin:0 0 12px;font-size:22px;line-height:1.3;color:#111827;">Подтверждение email</h1>`)
	fmt.Fprintf(&b, `<p style="margin:0 0 20px;font-size:15px;line-height:1.6;color:#4b5563;">Ваш код для <strong>%s</strong>:</p>`, safeLabel)
	fmt.Fprintf(&b, `<div style="margin:0 0 24px;padding:16px;text-align:center;background:#eff6ff;border:1px dashed #93c5fd;border-radius:12px;font-size:32px;font-weight:700;letter-spacing:8px;color:#1d4ed8;">%s</div>`, safeCode)
	if verifyURL != "" {
		fmt.Fprintf(&b, `<table role="presentation" cellpadding="0" cellspacing="0" style="margin:0 0 20px;"><tr><td style="border-radius:10px;background:#2563eb;"><a href="%s" style="display:inline-block;padding:14px 26px;font-size:15px;font-weight:600;color:#ffffff;text-decoration:none;border-radius:10px;">Подтвердить email</a></td></tr></table>`, safeURL)
		fmt.Fprintf(&b, `<p style="margin:0 0 20px;font-size:13px;line-height:1.6;color:#6b7280;">Или скопируйте ссылку в браузер:<br><a href="%s" style="color:#2563eb;word-break:break-all;">%s</a></p>`, safeURL, safeURL)
	}
	b.WriteString(`<p style="margin:0 0 8px;font-size:13px;line-height:1.6;color:#6b7280;">Код действует ограниченное время. Если вы не запрашивали его, просто проигнорируйте это письмо.</p>`)
	b.WriteString(`</td></tr><tr><td style="padding:18px 32px;background:#f9fafb;font-size:12px;color:#9ca3af;text-align:center;">— Jeogram Messenger</td></tr>`)
	b.WriteString(`</table></td></tr></table></body></html>`)
	return text.String(), b.String()
}

// buildMessage собирает простое RFC 5322-письмо: заголовки в UTF-8 (RFC 2047),
// тело в base64 (7-bit safe, не зависит от 8BITMIME на стороне SMTP-сервера).
func (m *Mailer) buildMessage(to, subject, body string) []byte {
	msg := strings.Builder{}
	msg.WriteString("From: " + m.cfg.From + "\r\n")
	msg.WriteString("To: " + to + "\r\n")
	msg.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", subject) + "\r\n")
	msg.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	msg.WriteString("MIME-Version: 1.0\r\n")
	msg.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	msg.WriteString("Content-Transfer-Encoding: base64\r\n")
	msg.WriteString("\r\n")
	msg.WriteString(wrapBase64([]byte(body)))
	return []byte(msg.String())
}

// buildMultipartMessage собирает multipart/alternative письмо с текстовой и
// HTML-версией. Каждая часть кодируется в base64.
func (m *Mailer) buildMultipartMessage(to, subject, textBody, htmlBody string) []byte {
	boundary := fmt.Sprintf("jeogram-%d", time.Now().UnixNano())
	msg := strings.Builder{}
	msg.WriteString("From: " + m.cfg.From + "\r\n")
	msg.WriteString("To: " + to + "\r\n")
	msg.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", subject) + "\r\n")
	msg.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	msg.WriteString("MIME-Version: 1.0\r\n")
	msg.WriteString("Content-Type: multipart/alternative; boundary=\"" + boundary + "\"\r\n")
	msg.WriteString("\r\n")
	msg.WriteString("--" + boundary + "\r\n")
	msg.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	msg.WriteString("Content-Transfer-Encoding: base64\r\n\r\n")
	msg.WriteString(wrapBase64([]byte(textBody)))
	msg.WriteString("\r\n--" + boundary + "\r\n")
	msg.WriteString("Content-Type: text/html; charset=UTF-8\r\n")
	msg.WriteString("Content-Transfer-Encoding: base64\r\n\r\n")
	msg.WriteString(wrapBase64([]byte(htmlBody)))
	msg.WriteString("\r\n--" + boundary + "--\r\n")
	return []byte(msg.String())
}

func wrapBase64(data []byte) string {
	encodedBody := base64.StdEncoding.EncodeToString(data)
	var wrapped strings.Builder
	for i := 0; i < len(encodedBody); i += 76 {
		end := i + 76
		if end > len(encodedBody) {
			end = len(encodedBody)
		}
		wrapped.WriteString(encodedBody[i:end])
		wrapped.WriteString("\r\n")
	}
	return wrapped.String()
}

func (m *Mailer) sendSMTP(ctx context.Context, to, subject, body string) error {
	return m.sendRawSMTP(ctx, to, m.buildMessage(to, subject, body))
}

func (m *Mailer) sendRawSMTP(ctx context.Context, to string, msg []byte) error {
	if ctx == nil {
		ctx = context.Background()
	}
	addr := net.JoinHostPort(m.cfg.Host, strconv.Itoa(m.cfg.Port))

	dialer := &net.Dialer{Timeout: 15 * time.Second}
	var (
		conn net.Conn
		err  error
	)
	if m.cfg.SSL {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{
			ServerName: m.cfg.Host,
			MinVersion: tls.VersionTLS12,
		})
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("smtp dial %s: %w", addr, err)
	}
	defer conn.Close()

	c, err := smtp.NewClient(conn, m.cfg.Host)
	if err != nil {
		return fmt.Errorf("smtp client: %w", err)
	}
	defer c.Close()

	// Порт 587: явный STARTTLS, если сервер его поддерживает.
	if !m.cfg.SSL {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(&tls.Config{
				ServerName: m.cfg.Host,
				MinVersion: tls.VersionTLS12,
			}); err != nil {
				return fmt.Errorf("smtp starttls: %w", err)
			}
		}
	}

	if m.cfg.User != "" {
		if ok, _ := c.Extension("AUTH"); ok {
			auth := smtp.PlainAuth("", m.cfg.User, m.cfg.Password, m.cfg.Host)
			if err := c.Auth(auth); err != nil {
				return fmt.Errorf("smtp auth: %w", err)
			}
		}
	}

	if err := c.Mail(m.cfg.From); err != nil {
		return fmt.Errorf("smtp MAIL FROM: %w", err)
	}
	if err := c.Rcpt(to); err != nil {
		return fmt.Errorf("smtp RCPT TO: %w", err)
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("smtp DATA: %w", err)
	}
	if _, err := w.Write(msg); err != nil {
		_ = w.Close()
		return fmt.Errorf("smtp write body: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp close body: %w", err)
	}
	if err := c.Quit(); err != nil {
		return fmt.Errorf("smtp quit: %w", err)
	}
	return nil
}
