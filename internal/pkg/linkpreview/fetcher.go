package linkpreview

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jeogram/messenger/internal/config"
	"golang.org/x/net/html"
)

// Preview — извлечённые метаданные ссылки (OpenGraph / Twitter Cards / HTML).
type Preview struct {
	URL         string `json:"url"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	ImageURL    string `json:"image_url,omitempty"`
	SiteName    string `json:"site_name,omitempty"`
	Type        string `json:"type,omitempty"`
}

// HashURL возвращает стабильный sha256-хеш нормализованного URL.
func HashURL(raw string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(raw)))
	return hex.EncodeToString(sum[:])
}

// ExtractURLs вытаскивает уникальные http(s)-ссылки из текста (без regexp-зависимостей).
func ExtractURLs(text string) []string {
	var out []string
	seen := map[string]bool{}
	fields := strings.FieldsFunc(text, func(r rune) bool {
		return r == ' ' || r == '\n' || r == '\r' || r == '\t' || r == '<' || r == '>' || r == '"' || r == '\'' || r == '(' || r == ')'
	})
	for _, f := range fields {
		candidate := strings.TrimRight(f, ".,;:!?)]}")
		lower := strings.ToLower(candidate)
		if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
			continue
		}
		u, err := url.Parse(candidate)
		if err != nil || u.Host == "" {
			continue
		}
		key := u.String()
		if !seen[key] {
			seen[key] = true
			out = append(out, key)
		}
	}
	return out
}

// Fetcher загружает OpenGraph-превью с SSRF-защитой.
type Fetcher struct {
	cfg    config.LinkPreviewConfig
	client *http.Client
}

// NewFetcher создаёт fetcher с таймаутом, лимитом размера и SSRF-защитой.
func NewFetcher(cfg config.LinkPreviewConfig) *Fetcher {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 4 * time.Second
	}
	if cfg.MaxBytes <= 0 {
		cfg.MaxBytes = 512 << 10
	}
	f := &Fetcher{cfg: cfg}
	dialer := &net.Dialer{Timeout: cfg.Timeout}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			var lastErr error
			for _, ip := range ips {
				if !f.ipAllowed(ip.IP) {
					lastErr = fmt.Errorf("blocked private/internal address %s", ip.IP.String())
					continue
				}
				conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
				if derr == nil {
					return conn, nil
				}
				lastErr = derr
			}
			if lastErr == nil {
				lastErr = errors.New("no allowed address")
			}
			return nil, lastErr
		},
		TLSHandshakeTimeout: cfg.Timeout,
		DisableKeepAlives:   true,
	}
	f.client = &http.Client{
		Timeout:   cfg.Timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return f.validateURL(req.URL)
		},
	}
	return f
}

func (f *Fetcher) ipAllowed(ip net.IP) bool {
	if f.cfg.AllowPrivate {
		return true
	}
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() {
		return false
	}
	return true
}

func (f *Fetcher) validateURL(u *url.URL) error {
	if u == nil {
		return errors.New("empty url")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("only http/https urls are supported")
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return errors.New("missing host")
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		if !f.cfg.AllowPrivate {
			return errors.New("local addresses are not allowed")
		}
	}
	if ip := net.ParseIP(host); ip != nil && !f.ipAllowed(ip) {
		return errors.New("private addresses are not allowed")
	}
	return nil
}

// Fetch загружает страницу и извлекает OpenGraph/Twitter/HTML метаданные.
func (f *Fetcher) Fetch(ctx context.Context, rawURL string) (*Preview, error) {
	rawURL = strings.TrimSpace(rawURL)
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, errors.New("invalid url")
	}
	if err := f.validateURL(u); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, f.cfg.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "JeogramLinkPreview/1.0 (+https://jeogram.local)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.1")
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("upstream status %d", resp.StatusCode)
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if ct != "" && !strings.Contains(ct, "text/html") && !strings.Contains(ct, "application/xhtml") {
		return nil, fmt.Errorf("unsupported content type %q", ct)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, f.cfg.MaxBytes))
	if err != nil {
		return nil, err
	}
	preview := parseHTML(body, resp.Request.URL)
	if preview.Title == "" && preview.Description == "" && preview.ImageURL == "" {
		return nil, errors.New("no preview metadata found")
	}
	return preview, nil
}

func parseHTML(body []byte, base *url.URL) *Preview {
	p := &Preview{URL: base.String()}
	meta := map[string]string{}
	var title string
	inTitle := false
	var titleBuf strings.Builder

	z := html.NewTokenizer(strings.NewReader(string(body)))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		switch tt {
		case html.StartTagToken, html.SelfClosingTagToken:
			tok := z.Token()
			name := strings.ToLower(tok.Data)
			if name == "title" {
				inTitle = true
				titleBuf.Reset()
				continue
			}
			if name != "meta" {
				continue
			}
			var key, content string
			for _, a := range tok.Attr {
				switch strings.ToLower(a.Key) {
				case "property", "name":
					key = strings.ToLower(strings.TrimSpace(a.Val))
				case "content":
					content = strings.TrimSpace(a.Val)
				}
			}
			if key != "" && content != "" {
				if _, exists := meta[key]; !exists {
					meta[key] = content
				}
			}
		case html.TextToken:
			if inTitle {
				titleBuf.WriteString(string(z.Text()))
			}
		case html.EndTagToken:
			if strings.EqualFold(string(z.Raw()), "</title>") {
				inTitle = false
				title = strings.TrimSpace(titleBuf.String())
			}
		}
	}
	// Надёжнее закрыть title по следующему тегу: парсер выше уже собрал текст.
	if title == "" && titleBuf.Len() > 0 {
		title = strings.TrimSpace(titleBuf.String())
	}

	pick := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(html.UnescapeString(meta[k])); v != "" {
				return v
			}
		}
		return ""
	}
	p.Title = pick("og:title", "twitter:title")
	if p.Title == "" {
		p.Title = strings.TrimSpace(html.UnescapeString(title))
	}
	p.Description = pick("og:description", "twitter:description", "description")
	p.SiteName = pick("og:site_name", "application-name")
	p.Type = pick("og:type")
	p.ImageURL = pick("og:image", "og:image:url", "twitter:image", "twitter:image:src")
	if p.ImageURL != "" {
		if rel, err := url.Parse(p.ImageURL); err == nil {
			p.ImageURL = base.ResolveReference(rel).String()
		}
	}
	p.Title = truncate(p.Title, 300)
	p.Description = truncate(p.Description, 600)
	p.SiteName = truncate(p.SiteName, 120)
	p.Type = truncate(p.Type, 32)
	p.ImageURL = truncate(p.ImageURL, 1000)
	return p
}

func truncate(s string, max int) string {
	s = strings.TrimSpace(s)
	if len([]rune(s)) <= max {
		return s
	}
	runes := []rune(s)
	if max > 1 {
		return string(runes[:max-1]) + "…"
	}
	return string(runes[:max])
}

var _ = utf8.RuneCountInString
