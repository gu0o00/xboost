// Package dnssrv implements the intercepting DNS server. This file parses
// the original XboxDownload Host.json format for compatibility.
package dnssrv

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strings"
)

// HostMappingEntry mirrors the original Models/Host/HostMappingEntry.cs.
// Ip is comma-separated (half-width or full-width), host names may use
// "example.com", "*example.com" or "*.example.com" wildcards.
type HostMappingEntry struct {
	IsEnabled bool   `json:"IsEnabled"`
	HostName  string `json:"HostName"`
	Ip        string `json:"Ip"`
	Note      string `json:"Note"`
}

// ParseHostFile reads and validates Host.json entries.
func ParseHostFile(path string) ([]HostMappingEntry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read host file: %w", err)
	}
	var entries []HostMappingEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("parse host file %s: %w", path, err)
	}
	return entries, nil
}

// SplitHostIPs splits the comma-separated Ip field, accepting both "," and
// the full-width "，", returning valid IPs (invalid entries are skipped).
func SplitHostIPs(s string) []net.IP {
	s = strings.ReplaceAll(s, "，", ",")
	var out []net.IP
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if ip := net.ParseIP(part); ip != nil {
			out = append(out, ip)
		}
	}
	return out
}

// HostKey normalizes a host name: strips leading "*"/"*." and lowercases,
// giving the exact-match key. The second return is the wildcard suffix
// (".example.com") when the entry is a wildcard, else "".
func HostKey(host string) (exact, wildcard string) {
	h := strings.ToLower(strings.TrimSpace(host))
	if strings.HasPrefix(h, "*") {
		h = strings.TrimPrefix(h, "*")
		if !strings.HasPrefix(h, ".") {
			h = "." + h
		}
		return strings.TrimPrefix(h, "."), h
	}
	return h, ""
}
