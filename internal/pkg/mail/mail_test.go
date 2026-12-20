package mail

import (
	"bufio"
	"context"
	"encoding/base64"
	"io"
	"mime"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/jeogram/messenger/internal/config"
)

// fakeSMTPServer — минимальный SMTP-сервер для проверки отправки писем без сети.
// Поддерживает AUTH PLAIN, MAIL FROM, RCPT TO, DATA.
func fakeSMTPServer(t *testing.T) (host string, port int, authLine chan string, dataCh chan string, closeFn func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	authLine = make(chan string, 1)
	dataCh = make(chan string, 1)
	connCh := make(chan net.Conn, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		connCh <- conn
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		r := bufio.NewReader(conn)
		write := func(s string) { _, _ = conn.Write([]byte(s + "\r\n")) }
		write("220 localhost ESMTP ready")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			upper := strings.ToUpper(line)
			switch {
			case strings.HasPrefix(upper, "EHLO"):
				write("250-localhost")
				write("250-AUTH PLAIN")
				write("250 OK")
			case strings.HasPrefix(upper, "AUTH PLAIN "):
				authLine <- strings.TrimPrefix(line, "AUTH PLAIN ")
				write("235 2.7.0 Authentication successful")
			case strings.HasPrefix(upper, "MAIL FROM:"):
				write("250 OK")
			case strings.HasPrefix(upper, "RCPT TO:"):
				write("250 OK")
			case upper == "DATA":
				write("354 End data with <CR><LF>.<CR><LF>")
				var sb strings.Builder
				for {
					dl, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if dl == ".\r\n" || dl == ".\n" {
						break
					}
					sb.WriteString(dl)
				}
				dataCh <- sb.String()
				write("250 OK queued")
			case upper == "QUIT":
				write("221 Bye")
				return
			default:
				write("250 OK")
			}
		}
	}()
	addr := ln.Addr().(*net.TCPAddr)
	return addr.IP.String(), addr.Port, authLine, dataCh, func() {
		_ = ln.Close()
		select {
		case conn := <-connCh:
			_ = conn.Close()
		case <-time.After(100 * time.Millisecond):
		}
		<-done
	}
}

func TestSendCodeSMTP(t *testing.T) {
	host, port, authCh, dataCh, closeFn := fakeSMTPServer(t)
	defer closeFn()

	m := New(config.SMTPConfig{
		Enabled:  true,
		Host:     host,
		Port:     port,
		User:     "sender@example.com",
		Password: "app-password",
		From:     "sender@example.com",
	})
	if err := m.SendCode(context.Background(), "recipient@example.com", "654321", "email_verify"); err != nil {
		t.Fatalf("SendCode: %v", err)
	}

	select {
	case auth := <-authCh:
		decoded, err := base64.StdEncoding.DecodeString(auth)
		if err != nil {
			t.Fatalf("decode auth: %v", err)
		}
		if want := "\x00sender@example.com\x00app-password"; string(decoded) != want {
			t.Fatalf("auth payload = %q, want %q", string(decoded), want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("SMTP server did not receive AUTH")
	}

	select {
	case raw := <-dataCh:
		head, body, ok := strings.Cut(raw, "\r\n\r\n")
		if !ok {
			t.Fatalf("malformed message: %q", raw)
		}
		if !strings.Contains(head, "From: sender@example.com") {
			t.Errorf("missing From header: %q", head)
		}
		if !strings.Contains(head, "To: recipient@example.com") {
			t.Errorf("missing To header: %q", head)
		}
		if !strings.Contains(head, "Content-Transfer-Encoding: base64") {
			t.Errorf("missing base64 header: %q", head)
		}
		var subj string
		for _, line := range strings.Split(head, "\r\n") {
			if strings.HasPrefix(line, "Subject: ") {
				subj, _ = new(mime.WordDecoder).DecodeHeader(strings.TrimPrefix(line, "Subject: "))
			}
		}
		if subj != "Код подтверждения Jeogram" {
			t.Errorf("subject = %q", subj)
		}
		decoded, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, strings.NewReader(body)))
		if err != nil {
			t.Fatalf("decode body: %v", err)
		}
		if !strings.Contains(string(decoded), "654321") {
			t.Errorf("body does not contain code: %q", string(decoded))
		}
		if !strings.Contains(string(decoded), "подтверждение email") {
			t.Errorf("body does not contain purpose label: %q", string(decoded))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("SMTP server did not receive DATA")
	}
}

func TestSendDevModeDoesNotDial(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close() // порт закрыт: любая попытка подключиться вернёт ошибку

	m := New(config.SMTPConfig{
		Enabled: false,
		Host:    "127.0.0.1",
		Port:    port,
	})
	if err := m.SendCode(context.Background(), "recipient@example.com", "111222", "email_verify"); err != nil {
		t.Fatalf("dev mode SendCode should not touch network, got: %v", err)
	}
}

func TestBuildMessageHeaders(t *testing.T) {
	m := New(config.SMTPConfig{From: "noreply@example.com"})
	raw := string(m.buildMessage("u@example.com", "Код подтверждения", "Привет"))
	head, _, _ := strings.Cut(raw, "\r\n\r\n")
	if strings.Contains(head, "Код подтверждения") {
		t.Errorf("subject must be RFC 2047 encoded, got: %q", head)
	}
	if !strings.Contains(head, "Content-Type: text/plain; charset=UTF-8") {
		t.Errorf("missing UTF-8 content type: %q", head)
	}
	if !strings.Contains(head, "Date: ") {
		t.Errorf("missing Date header: %q", head)
	}
}
