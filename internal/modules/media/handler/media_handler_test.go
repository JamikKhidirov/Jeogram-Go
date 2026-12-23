package handler

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestContentDispositionSanitizesFilename(t *testing.T) {
	got := contentDisposition("attachment", "evil\r\nX-Injected: 1\".png")
	if containsAny(got, "\r", "\n") {
		t.Fatalf("Content-Disposition contains control characters: %q", got)
	}
	if len(got) < len("attachment;") || got[:len("attachment;")] != "attachment;" {
		t.Fatalf("unexpected Content-Disposition: %q", got)
	}
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
	}
	return false
}

func TestServeRecording(t *testing.T) {
	dir := t.TempDir()
	content := []byte("0123456789abcdef")
	if err := os.WriteFile(filepath.Join(dir, "call.mp4"), content, 0o644); err != nil {
		t.Fatalf("write recording: %v", err)
	}
	h := &MediaHandler{}
	h.SetRecordingsDir(dir)
	r := chi.NewRouter()
	r.Get("/recordings/{file}", h.ServeRecording)

	// Full download.
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/recordings/call.mp4", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("full status = %d, want 200", rec.Code)
	}
	if rec.Body.String() != string(content) {
		t.Fatalf("full body = %q, want %q", rec.Body.String(), content)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "video/mp4" {
		t.Fatalf("Content-Type = %q, want video/mp4", ct)
	}

	// Range request.
	req := httptest.NewRequest(http.MethodGet, "/recordings/call.mp4", nil)
	req.Header.Set("Range", "bytes=2-5")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("range status = %d, want 206", rec.Code)
	}
	if rec.Body.String() != "2345" {
		t.Fatalf("range body = %q, want 2345", rec.Body.String())
	}

	// Missing file and traversal attempts.
	for _, path := range []string{"/recordings/missing.mp4", "/recordings/..%2Fsecret.mp4", "/recordings/.hidden"} {
		rec = httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", path, rec.Code)
		}
	}

	// Disabled directory.
	empty := chi.NewRouter()
	empty.Get("/recordings/{file}", (&MediaHandler{}).ServeRecording)
	rec = httptest.NewRecorder()
	empty.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/recordings/call.mp4", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unconfigured status = %d, want 404", rec.Code)
	}
}
