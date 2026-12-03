package dnssrv

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"xboost/internal/config"
)

func cfgWith(t *testing.T, mutate func(*config.Config)) *config.Config {
	t.Helper()
	cfg := config.Default()
	cfg.HostFile = filepath.Join(t.TempDir(), "Host.json")
	cfg.Region = "zh-CN"
	if mutate != nil {
		mutate(cfg)
	}
	return cfg
}

func TestSnapshotServiceMapping(t *testing.T) {
	cfg := cfgWith(t, func(c *config.Config) {
		c.ServiceIPs["XboxCn1"] = "1.2.3.4"
	})
	snap, err := BuildSnapshot(cfg, net.ParseIP("192.168.1.10"))
	if err != nil {
		t.Fatal(err)
	}
	ips, ok := snap.Resolve("assets1.xboxlive.cn", "A")
	if !ok || len(ips) != 1 || !ips[0].Equal(net.ParseIP("1.2.3.4")) {
		t.Errorf("XboxCn1 override not applied: %v %v", ips, ok)
	}
	// v6 family gets an empty answer for a handled host
	v6, ok6 := snap.Resolve("assets1.xboxlive.cn", "AAAA")
	if !ok6 || len(v6) != 0 {
		t.Errorf("want empty AAAA for handled host: %v %v", v6, ok6)
	}
}

func TestSnapshotRedirectHostsToLocalIP(t *testing.T) {
	cfg := cfgWith(t, nil) // no override, http enabled
	snap, err := BuildSnapshot(cfg, net.ParseIP("192.168.1.10"))
	if err != nil {
		t.Fatal(err)
	}
	// redirect hosts resolve to local IP so the :80 server handles them
	ips, ok := snap.Resolve("5.xb.delivery.microsoft.com", "A")
	if !ok || len(ips) != 1 || !ips[0].Equal(net.ParseIP("192.168.1.10")) {
		t.Errorf("redirect host not mapped to local IP: %v %v", ips, ok)
	}
	// hosts without override are handled but empty (fall through to upstream)
	hips, hok := snap.Resolve("assets1.xboxlive.cn", "A")
	if !hok || len(hips) != 0 {
		t.Errorf("unoverridden host should be empty-but-handled: %v %v", hips, hok)
	}
}

func TestSnapshotRedirectWithExplicitIP(t *testing.T) {
	cfg := cfgWith(t, func(c *config.Config) {
		c.ServiceIPs["XboxGlobal"] = "9.9.9.9"
	})
	snap, err := BuildSnapshot(cfg, net.ParseIP("192.168.1.10"))
	if err != nil {
		t.Fatal(err)
	}
	ips, ok := snap.Resolve("fg.microsoft.map.fastly.net", "A")
	if !ok || len(ips) != 1 || !ips[0].Equal(net.ParseIP("9.9.9.9")) {
		t.Errorf("explicit override should win over local IP: %v %v", ips, ok)
	}
}

func TestSnapshotSRVBlock(t *testing.T) {
	cfg := cfgWith(t, nil)
	snap, _ := BuildSnapshot(cfg, net.ParseIP("192.168.1.10"))
	if _, blocked := snap.SRVBlocked["assets-srvs.xboxlive.com"]; !blocked {
		t.Error("SRV blocklist missing assets-srvs.xboxlive.com")
	}
}

func TestSnapshotIPv6Filter(t *testing.T) {
	cfg := cfgWith(t, func(c *config.Config) {
		c.IPv6DomainFilter = true
	})
	snap, _ := BuildSnapshot(cfg, net.ParseIP("192.168.1.10"))
	if !snap.AAAABlocked {
		t.Error("AAAABlocked not set")
	}
}

func TestSnapshotAkamaiOverride(t *testing.T) {
	cfg := cfgWith(t, func(c *config.Config) {
		c.AkamaiCDNIP = "5.6.7.8"
	})
	snap, _ := BuildSnapshot(cfg, net.ParseIP("192.168.1.10"))
	for _, host := range []string{"assets1.xboxlive.com", "dl.delivery.mp.microsoft.com"} {
		ips, ok := snap.Resolve(host, "A")
		if !ok || len(ips) != 1 || !ips[0].Equal(net.ParseIP("5.6.7.8")) {
			t.Errorf("akamai override not applied to %s: %v", host, ips)
		}
	}
	// non-akamai group (XboxCn1) not overridden
	ips, ok := snap.Resolve("assets1.xboxlive.cn", "A")
	if !ok || len(ips) != 0 {
		t.Errorf("XboxCn1 should not get akamai override: %v", ips)
	}
}

func TestSnapshotHostFile(t *testing.T) {
	dir := t.TempDir()
	hostFile := filepath.Join(dir, "Host.json")
	content := `[
		{"IsEnabled": true, "HostName": "example.com", "Ip": "10.0.0.1，10.0.0.2", "Note": ""},
		{"IsEnabled": false, "HostName": "disabled.com", "Ip": "10.0.0.3", "Note": ""},
		{"IsEnabled": true, "HostName": "*.wild.example", "Ip": "10.0.0.4", "Note": ""}
	]`
	if err := os.WriteFile(hostFile, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := cfgWith(t, nil)
	cfg.HostFile = hostFile
	snap, err := BuildSnapshot(cfg, net.ParseIP("192.168.1.10"))
	if err != nil {
		t.Fatal(err)
	}
	// full-width comma split
	ips, ok := snap.Resolve("example.com", "A")
	if !ok || len(ips) != 2 {
		t.Errorf("full-width comma split failed: %v", ips)
	}
	// disabled entry not mapped
	if _, ok := snap.Resolve("disabled.com", "A"); ok {
		t.Error("disabled entry should be ignored")
	}
	// wildcard: exact key + suffix match
	wips, wok := snap.Resolve("foo.wild.example", "A")
	if !wok || len(wips) != 1 || !wips[0].Equal(net.ParseIP("10.0.0.4")) {
		t.Errorf("wildcard match failed: %v %v", wips, wok)
	}
}

func TestHostKeyWildcard(t *testing.T) {
	exact, wild := HostKey("*.Example.COM")
	if exact != "example.com" || wild != ".example.com" {
		t.Errorf("HostKey = %q,%q", exact, wild)
	}
	exact, wild = HostKey("plain.example.com")
	if exact != "plain.example.com" || wild != "" {
		t.Errorf("HostKey plain = %q,%q", exact, wild)
	}
}

func TestResolveCaseInsensitive(t *testing.T) {
	cfg := cfgWith(t, func(c *config.Config) {
		c.ServiceIPs["XboxCn1"] = "1.2.3.4"
	})
	snap, _ := BuildSnapshot(cfg, net.ParseIP("192.168.1.10"))
	ips, ok := snap.Resolve("ASSETS1.XBOXLIVE.CN", "A")
	if !ok || len(ips) != 1 {
		t.Errorf("case-insensitive resolve failed: %v %v", ips, ok)
	}
}

func TestSnapshotSRVBlockDisabled(t *testing.T) {
	cfg := cfgWith(t, func(c *config.Config) {
		c.SRVBlock = false
	})
	snap, err := BuildSnapshot(cfg, net.ParseIP("192.168.1.10"))
	if err != nil {
		t.Fatal(err)
	}
	if _, blocked := snap.SRVBlocked["assets-srvs.xboxlive.com"]; blocked {
		t.Error("srv_block=false should not block SRV queries")
	}
}

func TestSnapshotSRVBlockDefaultTrue(t *testing.T) {
	cfg := cfgWith(t, nil) // default
	snap, err := BuildSnapshot(cfg, net.ParseIP("192.168.1.10"))
	if err != nil {
		t.Fatal(err)
	}
	if _, blocked := snap.SRVBlocked["assets-srvs.xboxlive.com"]; !blocked {
		t.Error("srv_block default should be true and block SRV queries")
	}
}

func TestSnapshotSRVBlockDoesNotAffectOtherHosts(t *testing.T) {
	// SRV blocking must not change A/AAAA behavior for the same host
	cfg := cfgWith(t, func(c *config.Config) {
		c.SRVBlock = false
	})
	snap, err := BuildSnapshot(cfg, net.ParseIP("192.168.1.10"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.Resolve("assets1.xboxlive.cn", "A"); !ok {
		t.Error("A query for service host should still resolve when srv_block=false")
	}
}
