// Package config loads, validates and saves the xboost YAML configuration.
package config

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Defaults for system-wide paths. Overridable so non-root testing works.
var (
	DefaultConfigPath = "/etc/xboost/config.yaml"
	DefaultDataDir    = "/var/lib/xboost"
	DefaultRunDir     = "/run"
)

// DoH settings: upstream DNS-over-HTTPS (JSON API style, like the original).
type DoH struct {
	Enabled bool   `yaml:"enabled"`
	URL     string `yaml:"url"`
}

// Config is the full xboost configuration.
type Config struct {
	ListeningIP      string            `yaml:"listening_ip"`
	DNSEnabled       bool              `yaml:"dns_enabled"`
	HTTPEnabled      bool              `yaml:"http_enabled"`
	DNSPort          int               `yaml:"dns_port"`
	HTTPPort         int               `yaml:"http_port"`
	UpstreamDNS      string            `yaml:"upstream_dns"`
	DoH              DoH               `yaml:"doh"`
	IPv6DomainFilter bool              `yaml:"ipv6_domain_filter"`
	SRVBlock         bool              `yaml:"srv_block"`
	Region           string            `yaml:"region"`
	ServiceIPs       map[string]string `yaml:"service_ips"`
	AkamaiCDNIP      string            `yaml:"akamai_cdn_ip"`
	HostFile         string            `yaml:"host_file"`
	LogLevel         string            `yaml:"log_level"`
	LogFile          string            `yaml:"log_file"`
	DataDir          string            `yaml:"data_dir"`
	Web              Web               `yaml:"web,omitempty"`
}

// Default returns the built-in defaults.
func Default() *Config {
	return &Config{
		ListeningIP:      "",
		DNSEnabled:       true,
		HTTPEnabled:      true,
		DNSPort:          53,
		HTTPPort:         80,
		UpstreamDNS:      "",
		DoH:              DoH{Enabled: false, URL: "https://1.1.1.1/dns-query"},
		IPv6DomainFilter: false,
		SRVBlock:         true,
		Region:           detectRegion(),
		ServiceIPs: map[string]string{
			"XboxGlobal": "",
			"XboxCn1":    "",
			"XboxCn2":    "",
			"XboxApp":    "",
		},
		AkamaiCDNIP: "",
		HostFile:    filepath.Join(DefaultDataDir, "Host.json"),
		LogLevel:    "info",
		LogFile:     "",
		DataDir:     DefaultDataDir,
		Web:         Web{Bind: "127.0.0.1", Port: 29880},
	}
}

// Load reads the YAML file at path over the defaults and validates the result.
// A missing file returns the defaults (with the path recorded via error only
// when it exists but is unreadable); callers decide whether that is fatal.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Default(), nil
		}
		return nil, fmt.Errorf("read config: %w", err)
	}
	cfg, err := Decode(data)
	if err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	return cfg, nil
}

func Decode(data []byte) (*Config, error) {
	cfg := Default()
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(cfg); err != nil {
		return nil, fmt.Errorf("invalid YAML or unknown configuration field")
	}
	// ensure map non-nil when the YAML omitted service_ips
	if cfg.ServiceIPs == nil {
		cfg.ServiceIPs = Default().ServiceIPs
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Validate checks semantic constraints.
func (c *Config) Validate() error {
	if c.DNSPort < 1 || c.DNSPort > 65535 {
		return fmt.Errorf("dns_port %d out of range", c.DNSPort)
	}
	if c.HTTPPort < 1 || c.HTTPPort > 65535 {
		return fmt.Errorf("http_port %d out of range", c.HTTPPort)
	}
	if c.ListeningIP != "" {
		if net.ParseIP(c.ListeningIP) == nil {
			return fmt.Errorf("listening_ip %q is not a valid IP", c.ListeningIP)
		}
	}
	if c.UpstreamDNS != "" {
		if net.ParseIP(c.UpstreamDNS) == nil {
			return fmt.Errorf("upstream_dns %q is not a valid IP", c.UpstreamDNS)
		}
	}
	if c.AkamaiCDNIP != "" {
		if net.ParseIP(c.AkamaiCDNIP) == nil {
			return fmt.Errorf("akamai_cdn_ip %q is not a valid IP", c.AkamaiCDNIP)
		}
	}
	for key, ip := range c.ServiceIPs {
		if ip != "" && net.ParseIP(ip) == nil {
			return fmt.Errorf("service_ips.%s: %q is not a valid IP", key, ip)
		}
	}
	switch c.Region {
	case "zh-CN", "zh-TW", "zh-HK", "en":
	default:
		return fmt.Errorf("region %q invalid (use zh-CN, zh-TW, zh-HK or en)", c.Region)
	}
	return nil
}

// ServiceIP returns the configured override IP for a service key ("" if none).
func (c *Config) ServiceIP(key string) string {
	return c.ServiceIPs[key]
}

// Save writes the config back as YAML.
func (c *Config) Save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	if c.Web.Password != "" {
		return savePrivateConfig(path, data)
	}
	return os.WriteFile(path, data, 0o644)
}

// detectRegion guesses zh-CN vs en from the LANG environment.
func detectRegion() string {
	lang := os.Getenv("LANG") + ":" + os.Getenv("LC_ALL")
	switch {
	case strings.Contains(lang, "zh_CN"), strings.HasPrefix(lang, "zh") && !strings.Contains(lang, "zh_TW") && !strings.Contains(lang, "zh_HK"):
		return "zh-CN"
	case strings.Contains(lang, "zh_TW"), strings.Contains(lang, "zh_HK"):
		return "zh-TW"
	default:
		return "en"
	}
}
