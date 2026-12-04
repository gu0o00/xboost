package speedtest

import (
	"errors"
	"net/netip"

	"xboost/internal/ipdata"
)

type CandidateFilters struct {
	Carrier string
	Region  string
}

var (
	ErrInvalidCarrier = errors.New("unknown speedtest carrier")
	ErrInvalidRegion  = errors.New("unknown speedtest region")
)

var specialUseIPv4 = [...]netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
}

func IsCarrierKey(key string) bool {
	return key == "telecom" || key == "unicom" || key == "mobile"
}

func WebCandidates(list *ipdata.List, filters CandidateFilters) ([]ipdata.Entry, error) {
	if filters.Carrier != "" {
		if !IsCarrierKey(filters.Carrier) {
			return nil, ErrInvalidCarrier
		}
		list = list.FilterByRegion(filters.Carrier)
	}
	if filters.Region != "" {
		known := false
		for _, filter := range ipdata.RegionFilters {
			if filter.Key == filters.Region && !IsCarrierKey(filter.Key) {
				known = true
				break
			}
		}
		if !known {
			return nil, ErrInvalidRegion
		}
		list = list.FilterByRegion(filters.Region)
	}

	var unique []ipdata.Entry
	seen := make(map[netip.Addr]bool)
	for _, entry := range list.Entries {
		ip, ok := netip.AddrFromSlice(entry.IP)
		if !ok {
			continue
		}
		ip = ip.Unmap()
		if !publicIPv4(ip) || seen[ip] {
			continue
		}
		seen[ip] = true
		unique = append(unique, entry)
	}
	return unique, nil
}

func publicIPv4(ip netip.Addr) bool {
	if !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, prefix := range specialUseIPv4 {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}
