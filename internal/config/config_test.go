package config

import "testing"

func TestApplyLANRewritesLocalhostURLs(t *testing.T) {
	cfg := &Config{
		Media:   MediaConfig{BaseURL: "http://localhost:8080/media"},
		LiveKit: LiveKitConfig{PublicURL: "ws://localhost:7880"},
	}

	cfg.ApplyLAN("192.168.1.50")

	if cfg.LANIP != "192.168.1.50" {
		t.Fatalf("LANIP = %q, want 192.168.1.50", cfg.LANIP)
	}
	if got, want := cfg.Media.BaseURL, "http://192.168.1.50:8080/media"; got != want {
		t.Errorf("Media.BaseURL = %q, want %q", got, want)
	}
	if got, want := cfg.LiveKit.PublicURL, "ws://192.168.1.50:7880"; got != want {
		t.Errorf("LiveKit.PublicURL = %q, want %q", got, want)
	}
}

func TestApplyLANKeepsExplicitHosts(t *testing.T) {
	cfg := &Config{
		Media:   MediaConfig{BaseURL: "http://media.example.com/media"},
		LiveKit: LiveKitConfig{PublicURL: "wss://livekit.example.com"},
	}

	cfg.ApplyLAN("192.168.1.50")

	if got, want := cfg.Media.BaseURL, "http://media.example.com/media"; got != want {
		t.Errorf("Media.BaseURL = %q, want %q", got, want)
	}
	if got, want := cfg.LiveKit.PublicURL, "wss://livekit.example.com"; got != want {
		t.Errorf("LiveKit.PublicURL = %q, want %q", got, want)
	}
}

func TestApplyLANIgnoresEmptyIP(t *testing.T) {
	cfg := &Config{Media: MediaConfig{BaseURL: "http://localhost:8080/media"}}

	cfg.ApplyLAN("   ")

	if cfg.LANIP != "" {
		t.Errorf("LANIP = %q, want empty", cfg.LANIP)
	}
	if got, want := cfg.Media.BaseURL, "http://localhost:8080/media"; got != want {
		t.Errorf("Media.BaseURL = %q, want %q", got, want)
	}
}

func TestApplyPublicBaseURL(t *testing.T) {
	cfg := &Config{
		PublicBaseURL: "https://jeogram.example.com/",
		Media:         MediaConfig{BaseURL: "http://localhost:8080/media"},
	}

	cfg.ApplyPublicBaseURL()

	if got, want := cfg.PublicBaseURL, "https://jeogram.example.com"; got != want {
		t.Errorf("PublicBaseURL = %q, want %q", got, want)
	}
	if got, want := cfg.Media.BaseURL, "https://jeogram.example.com/media"; got != want {
		t.Errorf("Media.BaseURL = %q, want %q", got, want)
	}
}

func TestApplyPublicBaseURLEdgeCases(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		wantURL string
		wantMed string
	}{
		{"empty", "", "", "http://localhost:8080/media"},
		{"lan ip", "http://192.168.1.50:8080/", "http://192.168.1.50:8080", "http://192.168.1.50:8080/media"},
		{"bad scheme", "ftp://example.com", "ftp://example.com", "http://localhost:8080/media"},
		{"no host", "https://", "https://", "http://localhost:8080/media"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &Config{
				PublicBaseURL: tc.raw,
				Media:         MediaConfig{BaseURL: "http://localhost:8080/media"},
			}
			cfg.ApplyPublicBaseURL()
			if cfg.PublicBaseURL != tc.wantURL {
				t.Errorf("PublicBaseURL = %q, want %q", cfg.PublicBaseURL, tc.wantURL)
			}
			if cfg.Media.BaseURL != tc.wantMed {
				t.Errorf("Media.BaseURL = %q, want %q", cfg.Media.BaseURL, tc.wantMed)
			}
		})
	}
}

func TestPublicBaseAndAddress(t *testing.T) {
	cfg := &Config{
		HTTP:          HTTPConfig{Host: "0.0.0.0", Port: 8080},
		LANIP:         "192.168.1.50",
		PublicBaseURL: "https://jeogram.example.com",
	}
	if got, want := cfg.PublicBase(), "https://jeogram.example.com"; got != want {
		t.Errorf("PublicBase() = %q, want %q", got, want)
	}
	scheme, host := cfg.PublicAddress()
	if scheme != "https" || host != "jeogram.example.com" {
		t.Errorf("PublicAddress() = (%q, %q), want (https, jeogram.example.com)", scheme, host)
	}

	cfg.PublicBaseURL = ""
	if got, want := cfg.PublicBase(), "http://192.168.1.50:8080"; got != want {
		t.Errorf("PublicBase() = %q, want %q", got, want)
	}
	scheme, host = cfg.PublicAddress()
	if scheme != "http" || host != "192.168.1.50:8080" {
		t.Errorf("PublicAddress() = (%q, %q), want (http, 192.168.1.50:8080)", scheme, host)
	}
}

func TestIsLoopbackBind(t *testing.T) {
	cases := []struct {
		host string
		want bool
	}{
		{"localhost", true},
		{"127.0.0.1", true},
		{"::1", true},
		{"[::1]", true},
		{"0.0.0.0", false},
		{"", false},
		{"192.168.1.50", false},
	}
	for _, tc := range cases {
		cfg := &Config{HTTP: HTTPConfig{Host: tc.host}}
		if got := cfg.IsLoopbackBind(); got != tc.want {
			t.Errorf("IsLoopbackBind(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}
}
