package dnssrv

import (
	"context"
	"net"
	"os"
	"strings"
	"time"
)

func ctx0() context.Context { return context.Background() }

// DetectUpstream picks a raw UDP relay target: the configured IP first,
// then usable resolv.conf nameservers, then the systemd-resolved stub
// (127.0.0.53, usable because it forwards through the host), and finally the
// region fallback (114.114.114.114 for zh-CN, 8.8.8.8 otherwise).
func DetectUpstream(configured string, isZh bool) *net.UDPAddr {
	if configured != "" {
		if ip := net.ParseIP(configured); ip != nil {
			return &net.UDPAddr{IP: ip, Port: 53}
		}
	}
	var stub *net.UDPAddr
	for _, ns := range systemNameservers() {
		ip := net.ParseIP(ns)
		if ip == nil {
			continue
		}
		if isUsableDNS(ip) {
			return &net.UDPAddr{IP: ip, Port: 53}
		}
		if ip.IsLoopback() && ip.String() == "127.0.0.53" {
			stub = &net.UDPAddr{IP: ip, Port: 53}
		}
	}
	if stub != nil {
		return stub
	}
	fallback := "8.8.8.8"
	if isZh {
		fallback = "114.114.114.114"
	}
	return &net.UDPAddr{IP: net.ParseIP(fallback), Port: 53}
}

// isUsableDNS filters loopback/link-local/multicast/unspecified resolvers.
func isUsableDNS(ip net.IP) bool {
	return !(ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified())
}

// systemNameservers reads /etc/resolv.conf.
func systemNameservers() []string {
	data, err := os.ReadFile("/etc/resolv.conf")
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) >= 2 && fields[0] == "nameserver" {
			out = append(out, fields[1])
		}
	}
	return out
}

// unused guard
var _ = time.Second
