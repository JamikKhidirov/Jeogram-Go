package netutil

import "testing"

func TestIPRankPrefersHomeLAN(t *testing.T) {
	cases := []struct {
		ip    string
		rank  int
		about string
	}{
		{"192.168.31.15", 0, "home Wi-Fi"},
		{"10.1.2.3", 1, "corporate LAN"},
		{"172.26.80.1", 2, "Docker/WSL"},
		{"8.8.8.8", 3, "public"},
		{"not-an-ip", 4, "invalid"},
	}
	for _, tc := range cases {
		if got := ipRank(tc.ip); got != tc.rank {
			t.Errorf("ipRank(%q) = %d, want %d (%s)", tc.ip, got, tc.rank, tc.about)
		}
	}
}

func TestLocalIPv4sExcludesLoopback(t *testing.T) {
	for _, ip := range LocalIPv4s() {
		if ip == "127.0.0.1" || ip == "::1" {
			t.Errorf("LocalIPv4s returned loopback address %q", ip)
		}
	}
}

func TestInContainer(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("DOCKER_CONTAINER", "1")
	if !InContainer() {
		t.Error("InContainer() = false, want true with DOCKER_CONTAINER set")
	}
}
