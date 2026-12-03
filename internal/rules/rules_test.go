package rules

import (
	"strings"
	"testing"
)

func TestLookup(t *testing.T) {
	cases := []struct {
		host string
		want string
		ok   bool
	}{
		{"assets1.xboxlive.com", "XboxGlobal", true},
		{"ASSETS1.XBOXLIVE.COM", "XboxGlobal", true},
		{"fg.microsoft.map.fastly.net", "XboxGlobal", true}, // redirect host
		{"dl.delivery.mp.microsoft.com", "XboxApp", true},
		{"tlu.dl.delivery.mp.microsoft.com", "XboxApp", true},
		{"1d.tlu.dl.delivery.mp.microsoft.com", "XboxApp", true},
		{"dlassets2.xboxlive.cn", "XboxCn2", true},
		{"gst.prod.dl.playstation.net", "", false}, // not in v1
	}
	for _, c := range cases {
		key, ok := Lookup(c.host)
		if key != c.want || ok != c.ok {
			t.Errorf("Lookup(%q) = %q,%v want %q,%v", c.host, key, ok, c.want, c.ok)
		}
	}
}

func TestSRVBlocked(t *testing.T) {
	want := []string{
		"assets-srvs.xboxlive.com",
		"assets-srvs-net.trafficmanager.net",
		"assets-srvs-apac.delivery.microsoft.com",
		"assets-srvs-na.delivery.microsoft.net",
	}
	if len(SRVBlocked) != len(want) {
		t.Fatalf("SRVBlocked has %d entries, want %d", len(SRVBlocked), len(want))
	}
	for i, w := range want {
		if SRVBlocked[i] != w {
			t.Errorf("SRVBlocked[%d] = %q want %q", i, SRVBlocked[i], w)
		}
	}
}

func TestExportDnsmasq(t *testing.T) {
	out := Export("XboxCn1", "1.2.3.4", FormatDnsmasq)
	if !strings.Contains(out, "address=/assets1.xboxlive.cn/1.2.3.4\n") {
		t.Errorf("missing assets1 line: %q", out)
	}
	if !strings.HasPrefix(out, "# Xbox CN1\n") {
		t.Errorf("missing description header: %q", out)
	}
}

func TestExportHostsAkamai(t *testing.T) {
	out := Export("Akamai", "5.6.7.8", FormatHosts)
	for _, h := range []string{
		"5.6.7.8 assets1.xboxlive.com\n",
		"5.6.7.8 dl.delivery.mp.microsoft.com\n",
	} {
		if !strings.Contains(out, h) {
			t.Errorf("missing %q", h)
		}
	}
	if strings.Contains(out, "0.0.0.0") {
		t.Errorf("unexpected blacklist entry in v1 groups: %q", out)
	}
}
