package mail

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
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

// Send отправляет письмо получателю.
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

// SendCode отправляет код подтверждения указанного назначения.
func (m *Mailer) SendCode(ctx context.Context, to, code, purpose string) error {
	subject := "Код подтверждения Jeogram"
	body := fmt.Sprintf(
		"Здравствуйте!\r\n\r\n"+
			"Ваш код для «%s»: %s\r\n"+
			"Код действует ограниченное время.\r\n\r\n"+
			"Если вы не запрашивали код, просто проигнорируйте это письмо.\r\n"+
			"— Jeogram\r\n",
		purposeLabel(purpose), code,
	)
	return m.Send(ctx, to, subject, body)
}

func purposeLabel(purpose string) string {
	switch purpose {
	case "email_verify":
		return "подтверждение email"
	case "phone_otp":
		return "вход по номеру телефона"
	case "password_reset":
		return "сброс пароля"
	case "email_change":
		return "смена email"
	case "phone_change":
		return "смена телефона"
	default:
		if purpose == "" {
			return "подтверждение"
		}
		return purpose
	}
}

// buildMessage собирает RFC 5322-письмо: заголовки в UTF-8 (RFC 2047),
// тело в base64 (7-bit safe, не зависит от 8BITMIME на стороне SMTP-сервера).
func (m *Mailer) buildMessage(to, subject, body string) []byte {
	encodedBody := base64.StdEncoding.EncodeToString([]byte(body))
	var wrapped strings.Builder
	for i := 0; i < len(encodedBody); i += 76 {
		end := i + 76
		if end > len(encodedBody) {
			end = len(encodedBody)
		}
		wrapped.WriteString(encodedBody[i:end])
		wrapped.WriteString("\r\n")
	}

	msg := strings.Builder{}
	msg.WriteString("From: " + m.cfg.From + "\r\n")
	msg.WriteString("To: " + to + "\r\n")
	msg.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", subject) + "\r\n")
	msg.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	msg.WriteString("MIME-Version: 1.0\r\n")
	msg.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	msg.WriteString("Content-Transfer-Encoding: base64\r\n")
	msg.WriteString("\r\n")
	msg.WriteString(wrapped.String())
	return []byte(msg.String())
}

func (m *Mailer) sendSMTP(ctx context.Context, to, subject, body string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	addr := net.JoinHostPort(m.cfg.Host, strconv.Itoa(m.cfg.Port))
	msg := m.buildMessage(to, subject, body)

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
