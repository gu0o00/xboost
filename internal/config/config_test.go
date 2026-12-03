package config

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadDefaultsOnMissingFile(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "nope.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.DNSEnabled || cfg.DNSPort != 53 || cfg.HTTPPort != 80 {
		t.Errorf("bad defaults: %+v", cfg)
	}
	if cfg.ServiceIP("XboxGlobal") != "" {
		t.Errorf("want empty override, got %q", cfg.ServiceIP("XboxGlobal"))
	}
}

func TestLoadOverrides(t *testing.T) {
	path := write(t, "dns_port: 5353\nregion: \"en\"\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DNSPort != 5353 || cfg.Region != "en" {
		t.Errorf("overrides not applied: dns_port=%d region=%s", cfg.DNSPort, cfg.Region)
	}
	// defaults still present for unset fields
	if !cfg.DNSEnabled {
		t.Error("dns_enabled default lost")
	}
}

func TestUnknownFieldRejected(t *testing.T) {
	path := write(t, "dns_ports: 53\n")
	if _, err := Load(path); err == nil {
		t.Fatal("want error for unknown field")
	}
}

func TestValidateBadIP(t *testing.T) {
	path := write(t, "upstream_dns: \"not-an-ip\"\n")
	if _, err := Load(path); err == nil {
		t.Fatal("want validation error")
	}
}

func TestValidateBadRegion(t *testing.T) {
	path := write(t, "region: \"fr\"\n")
	if _, err := Load(path); err == nil {
		t.Fatal("want region validation error")
	}
}

func TestServiceIPValidation(t *testing.T) {
	path := write(t, "service_ips:\n  XboxGlobal: \"1.1.1.1\"\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ServiceIP("XboxGlobal") != "1.1.1.1" {
		t.Errorf("override not loaded: %+v", cfg.ServiceIPs)
	}
	path = write(t, "service_ips:\n  XboxGlobal: \"bogus\"\n")
	if _, err := Load(path); err == nil {
		t.Fatal("want service ip validation error")
	}
}

func TestSaveRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.yaml")
	cfg := Default()
	cfg.DNSPort = 5353
	cfg.Region = "en"
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.DNSPort != 5353 || reloaded.Region != "en" {
		t.Errorf("round trip lost fields: %+v", reloaded)
	}
}
