package linkpreview

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jeogram/messenger/internal/config"
)

func TestExtractURLsAndHash(t *testing.T) {
	urls := ExtractURLs("see https://example.com/a?b=1, and (http://example.org/x). https://example.com/a?b=1")
	if len(urls) != 2 {
		t.Fatalf("expected 2 unique urls, got %#v", urls)
	}
	if urls[0] != "https://example.com/a?b=1" {
		t.Errorf("unexpected first url: %q", urls[0])
	}
	if HashURL(urls[0]) == HashURL(urls[1]) || len(HashURL(urls[0])) != 64 {
		t.Error("unexpected hash values")
	}
}

func TestFetcherBlocksPrivateByDefault(t *testing.T) {
	f := NewFetcher(config.LinkPreviewConfig{Timeout: time.Second, MaxBytes: 4096})
	for _, raw := range []string{"http://127.0.0.1:8080/x", "http://localhost/x", "http://10.0.0.1/x", "http://[::1]/x", "file:///etc/passwd"} {
		if _, err := f.Fetch(context.Background(), raw); err == nil {
			t.Errorf("expected %s to be blocked", raw)
		}
	}
}

func TestFetcherParsesOpenGraphFromLocalServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/page", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><head>
<title>Fallback title</title>
<meta property="og:title" content="OG Title">
<meta property="og:description" content="OG Description">
<meta property="og:site_name" content="Example Site">
<meta property="og:image" content="/img.png">
</head><body></body></html>`))
	}))
	defer srv.Close()

	f := NewFetcher(config.LinkPreviewConfig{Timeout: 2 * time.Second, MaxBytes: 64 << 10, AllowPrivate: true})
	p, err := f.Fetch(context.Background(), srv.URL+"/redirect")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if p.Title != "OG Title" || p.Description != "OG Description" || p.SiteName != "Example Site" {
		t.Fatalf("unexpected preview: %+v", p)
	}
	if !strings.HasSuffix(p.ImageURL, "/img.png") {
		t.Errorf("image url not resolved: %q", p.ImageURL)
	}
}

func TestFetcherRejectsNonHTMLAndErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		case "/404":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprint(w, `<html><head></head><body>empty</body></html>`)
		}
	}))
	defer srv.Close()
	f := NewFetcher(config.LinkPreviewConfig{Timeout: 2 * time.Second, MaxBytes: 4096, AllowPrivate: true})
	for _, path := range []string{"/json", "/404", "/empty"} {
		if _, err := f.Fetch(context.Background(), srv.URL+path); err == nil {
			t.Errorf("expected error for %s", path)
		}
	}
}
