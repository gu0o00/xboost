package speedtest

import (
	"errors"
	"fmt"
	"net"
	"testing"

	"xboost/internal/ipdata"
)

func TestWebCandidatesFiltersAllMatches(t *testing.T) {
	list := &ipdata.List{Name: "XboxCn1"}
	for i := 1; i <= 30; i++ {
		list.Entries = append(list.Entries, ipdata.Entry{IP: net.ParseIP(fmt.Sprintf("1.2.3.%d", i)), Location: "香港 电信"})
	}
	for _, ip := range []string{"::ffff:1.2.3.1", "127.0.0.1", "10.10.1.1", "169.254.1.1", "100.64.5.6", "2001:4860:4860::8888", "192.0.2.1", "198.18.0.1", "240.0.0.1"} {
		list.Entries = append(list.Entries, ipdata.Entry{IP: net.ParseIP(ip), Location: "香港 电信"})
	}
	list.Entries = append(list.Entries,
		ipdata.Entry{IP: net.ParseIP("1.2.3.31"), Location: "香港 联通"},
		ipdata.Entry{IP: net.ParseIP("1.2.3.32"), Location: "日本 电信"},
		ipdata.Entry{IP: net.ParseIP("1.2.3.33"), Location: "香港"},
	)
	entries, err := WebCandidates(list, CandidateFilters{Carrier: "telecom", Region: "hk"})
	if err != nil || len(entries) != 30 {
		t.Fatalf("filtered %d: %v", len(entries), err)
	}
	for i, e := range entries {
		if e.IP.String() != fmt.Sprintf("1.2.3.%d", i+1) {
			t.Fatalf("entry %d = %v", i, e.IP)
		}
	}
	if entries, err := WebCandidates(list, CandidateFilters{Region: "hk"}); err != nil || len(entries) != 32 || entries[31].IP.String() != "1.2.3.33" {
		t.Fatalf("region only: %v, %v", entries, err)
	}
	if entries, err := WebCandidates(list, CandidateFilters{Carrier: "mobile", Region: "hk"}); err != nil || len(entries) != 0 {
		t.Fatalf("empty intersection: %v, %v", entries, err)
	}
	if _, err := WebCandidates(list, CandidateFilters{Carrier: "hk"}); !errors.Is(err, ErrInvalidCarrier) {
		t.Fatalf("invalid carrier: %v", err)
	}
	if _, err := WebCandidates(list, CandidateFilters{Region: "telecom"}); !errors.Is(err, ErrInvalidRegion) {
		t.Fatalf("invalid region: %v", err)
	}
}
