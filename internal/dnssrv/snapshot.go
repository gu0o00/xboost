package dnssrv

import (
	"fmt"
	"net"
	"sort"

	"xboost/internal/config"
	"xboost/internal/rules"
)

// wildcardEntry is a suffix-match host mapping, longest-suffix-first order.
type wildcardEntry struct {
	suffix string
	ips    []net.IP
}

// Snapshot is an immutable DNS mapping set. Rebuilt atomically on config
// reload (mirrors the original's Volatile.Write/Read of immutable maps).
type Snapshot struct {
	IPv4Exact    map[string][]net.IP
	IPv6Exact    map[string][]net.IP
	IPv4Wildcard []wildcardEntry
	IPv6Wildcard []wildcardEntry
	SRVBlocked   map[string]struct{}
	AAAABlocked  bool
	LocalIP      net.IP // advertised local IP for redirect hosts
}

// BuildSnapshot computes the mapping set from config. Redirect hosts of a
// service resolve to LocalIP when http is enabled and no explicit service IP
// is configured (this is what routes traffic to the 302 server, original
// DnsConnectionListener.AddDnsMappings).
func BuildSnapshot(cfg *config.Config, localIP net.IP) (*Snapshot, error) {
	s := &Snapshot{
		IPv4Exact:   map[string][]net.IP{},
		IPv6Exact:   map[string][]net.IP{},
		SRVBlocked:  map[string]struct{}{},
		AAAABlocked: cfg.IPv6DomainFilter,
		LocalIP:     localIP,
	}
	if cfg.SRVBlock {
		for _, host := range rules.SRVBlocked {
			s.SRVBlocked[host] = struct{}{}
		}
	}

	// Service rules.
	for _, svc := range rules.Services {
		override := cfg.ServiceIP(svc.Key)
		akamaiOverride := cfg.AkamaiCDNIP
		// Original behavior (DnsConnectionListener.cs:443-455): in zh-CN
		// region with no explicit XboxGlobal override, the .com hosts
		// resolve to the local machine so the :80 server 302s them to .cn.
		// Explicit overrides (service IP or akamai) still win.
		zhLocalXboxGlobal := svc.Key == "XboxGlobal" && cfg.Region == "zh-CN" &&
			override == "" && akamaiOverride == "" && cfg.HTTPEnabled
		for _, host := range svc.Hosts {
			ips := pickIPs(override, akamaiOverride, svc.Key)
			if zhLocalXboxGlobal {
				ips = []net.IP{localIP}
			}
			s.set(host, ips)
		}
		for _, host := range svc.Redirects {
			if cfg.HTTPEnabled && override == "" {
				// redirect to local machine so the :80 302 server handles it
				s.set(host, []net.IP{localIP})
			} else {
				s.set(host, pickIPs(override, akamaiOverride, svc.Key))
			}
		}
		for _, host := range svc.Blacklist {
			// empty answers both families
			s.IPv4Exact[host] = nil
			s.IPv6Exact[host] = nil
		}
	}

	// Host.json user entries.
	entries, err := ParseHostFile(cfg.HostFile)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if !e.IsEnabled {
			continue
		}
		ips := SplitHostIPs(e.Ip)
		exact, wildcard := HostKey(e.HostName)
		if wildcard != "" {
			s.addWildcard(wildcard, ips)
			if _, ok := s.IPv4Exact[exact]; !ok {
				s.set(exact, ips)
			}
		} else {
			s.set(exact, ips)
		}
	}
	sortWildcards(s.IPv4Wildcard)
	sortWildcards(s.IPv6Wildcard)
	return s, nil
}

// pickIPs decides the answer IPs for a service host: explicit override, the
// akamai one-IP override, or empty (resolver falls through to upstream).
func pickIPs(override, akamaiOverride, key string) []net.IP {
	if override != "" {
		if ip := net.ParseIP(override); ip != nil {
			return []net.IP{ip}
		}
	}
	if akamaiOverride != "" && containsStr(rules.AkamaiKeys(), key) {
		if ip := net.ParseIP(akamaiOverride); ip != nil {
			return []net.IP{ip}
		}
	}
	return nil
}

func containsStr(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// set writes a host into the exact maps, splitting v4/v6. A host with only
// v4 records is still registered (empty) for AAAA so the name counts as
// handled and short-circuits like the original service map.
func (s *Snapshot) set(host string, ips []net.IP) {
	var v4, v6 []net.IP
	for _, ip := range ips {
		if ip.To4() != nil {
			v4 = append(v4, ip)
		} else {
			v6 = append(v6, ip)
		}
	}
	if _, ok := s.IPv4Exact[host]; !ok || v4 != nil {
		if v4 == nil {
			if _, exists := s.IPv4Exact[host]; !exists {
				s.IPv4Exact[host] = nil
			}
		} else {
			s.IPv4Exact[host] = append(s.IPv4Exact[host], v4...)
		}
	}
	if _, ok := s.IPv6Exact[host]; !ok || v6 != nil {
		if v6 == nil {
			if _, exists := s.IPv6Exact[host]; !exists {
				s.IPv6Exact[host] = nil
			}
		} else {
			s.IPv6Exact[host] = append(s.IPv6Exact[host], v6...)
		}
	}
}

func (s *Snapshot) addWildcard(suffix string, ips []net.IP) {
	for i := range s.IPv4Wildcard {
		if s.IPv4Wildcard[i].suffix == suffix {
			mergeIPs(&s.IPv4Wildcard[i].ips, ips, false)
			mergeIPs(&s.IPv6Wildcard[i].ips, ips, true)
			return
		}
	}
	var v4, v6 []net.IP
	mergeIPs(&v4, ips, false)
	mergeIPs(&v6, ips, true)
	s.IPv4Wildcard = append(s.IPv4Wildcard, wildcardEntry{suffix, v4})
	s.IPv6Wildcard = append(s.IPv6Wildcard, wildcardEntry{suffix, v6})
}

func mergeIPs(dst *[]net.IP, ips []net.IP, v6 bool) {
	for _, ip := range ips {
		isV4 := ip.To4() != nil
		if isV4 == v6 {
			continue
		}
		*dst = append(*dst, ip)
	}
}

func sortWildcards(w []wildcardEntry) {
	sort.SliceStable(w, func(i, j int) bool {
		return len(w[i].suffix) > len(w[j].suffix)
	})
}

// Resolve returns the answer IPs for a query name for the given family
// (qtype "A" or "AAAA") and whether the name is handled by the snapshot.
// Wildcard matches use the longest suffix first.
func (s *Snapshot) Resolve(name, family string) ([]net.IP, bool) {
	name = lowerName(name)
	var exact map[string][]net.IP
	var wild []wildcardEntry
	if family == "A" {
		exact, wild = s.IPv4Exact, s.IPv4Wildcard
	} else {
		exact, wild = s.IPv6Exact, s.IPv6Wildcard
	}
	if ips, ok := exact[name]; ok {
		return shuffleCap(ips), true
	}
	for _, w := range wild {
		if len(name) > len(w.suffix) && name[len(name)-len(w.suffix):] == w.suffix {
			return shuffleCap(w.ips), true
		}
	}
	return nil, false
}

// shuffleCap shuffles the answer records and caps them at 16 (original
// OrderBy(Random).Take(16)).
func shuffleCap(ips []net.IP) []net.IP {
	out := make([]net.IP, len(ips))
	copy(out, ips)
	randShuffle(out)
	if len(out) > 16 {
		out = out[:16]
	}
	return out
}

func lowerName(s string) string {
	b := []byte(s)
	for i := range b {
		if b[i] >= 'A' && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}

var _ = fmt.Sprintf // keep fmt for future error wrapping
