// Package netutil содержит небольшие сетевые утилиты: определение адресов
// этого компьютера в локальной сети (Wi-Fi/LAN).
package netutil

import (
	"net"
	"os"
	"sort"
	"strings"
)

// LocalIPv4s возвращает IPv4-адреса активных сетевых интерфейсов, кроме
// loopback. Адреса приватных диапазонов (192.168.x.x, 10.x.x.x, 172.16-31.x.x)
// идут первыми — обычно именно они нужны для доступа с телефона по Wi-Fi.
func LocalIPv4s() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	ips := make([]string, 0, 4)
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipNet.IP.To4()
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			s := ip.String()
			if seen[s] {
				continue
			}
			seen[s] = true
			ips = append(ips, s)
		}
	}
	sort.SliceStable(ips, func(i, j int) bool {
		return ipRank(ips[i]) < ipRank(ips[j])
	})
	return ips
}

// PrimaryIPv4 возвращает наиболее вероятный адрес компьютера в локальной сети
// (обычно 192.168.x.x — домашний Wi-Fi) или пустую строку, если адрес не найден.
func PrimaryIPv4() string {
	ips := LocalIPv4s()
	if len(ips) == 0 {
		return ""
	}
	return ips[0]
}

// InContainer сообщает, что процесс, скорее всего, запущен в Docker/Kubernetes.
// В контейнере автоопределение LAN-IP бессмысленно: оно вернёт внутренний
// адрес контейнера, а не адрес хоста в Wi-Fi-сети.
func InContainer() bool {
	if os.Getenv("KUBERNETES_SERVICE_HOST") != "" || os.Getenv("DOCKER_CONTAINER") != "" {
		return true
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	return false
}

// ipRank задаёт приоритет адресов: 192.168.x.x (домашний Wi-Fi) → 10.x.x.x →
// 172.16-31.x.x (часто Docker/WSL) → остальные.
func ipRank(raw string) int {
	ip := net.ParseIP(raw)
	if ip == nil {
		return 4
	}
	switch {
	case ip.IsPrivate() && strings.HasPrefix(raw, "192.168."):
		return 0
	case ip.IsPrivate() && strings.HasPrefix(raw, "10."):
		return 1
	case ip.IsPrivate():
		return 2
	default:
		return 3
	}
}
