package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"syscall"

	"xboost/internal/config"
	"xboost/internal/dnssrv"
	"xboost/internal/rules"
)

var (
	ErrConfigConflict       = errors.New("config changed since it was read")
	ErrInvalidMappingConfig = errors.New("invalid mapping config")
	ErrConfigUnavailable    = errors.New("mapping config unavailable")
)

type MappingConfig struct {
	ServiceIPs       map[string]string `json:"service_ips"`
	AkamaiCDNIP      string            `json:"akamai_cdn_ip"`
	SRVBlock         bool              `json:"srv_block"`
	IPv6DomainFilter bool              `json:"ipv6_domain_filter"`
}

func (a *App) ReadMappingConfig() (MappingConfig, string, error) {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	raw, _, err := readMappingFile(a.cfgPath)
	if err != nil {
		return MappingConfig{}, "", fmt.Errorf("%w: %w", ErrConfigUnavailable, err)
	}
	cfg, err := config.Decode(raw)
	if err != nil {
		return MappingConfig{}, "", fmt.Errorf("%w: %w", ErrConfigUnavailable, err)
	}
	if cfg.Web.Password != "" && config.CheckPrivateConfigFile(a.cfgPath) != nil {
		return MappingConfig{}, "", ErrConfigUnavailable
	}
	view := MappingConfig{ServiceIPs: make(map[string]string), AkamaiCDNIP: cfg.AkamaiCDNIP, SRVBlock: cfg.SRVBlock, IPv6DomainFilter: cfg.IPv6DomainFilter}
	for _, key := range rules.Keys() {
		view.ServiceIPs[key] = cfg.ServiceIP(key)
	}
	return view, configRevision(raw), nil
}

func (a *App) UpdateMappingConfig(next MappingConfig, expectedRevision string) (string, error) {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	raw, st, err := readMappingFile(a.cfgPath)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrConfigUnavailable, err)
	}
	if configRevision(raw) != expectedRevision {
		return "", ErrConfigConflict
	}
	disk, err := config.Decode(raw)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrConfigUnavailable, err)
	}
	if disk.Web.Password != "" && config.CheckPrivateConfigFile(a.cfgPath) != nil {
		return "", ErrConfigUnavailable
	}
	keys := rules.Keys()
	if len(next.ServiceIPs) != len(keys) || !validOverride(next.AkamaiCDNIP) {
		return "", ErrInvalidMappingConfig
	}
	active := *a.cfg
	active.ServiceIPs = maps.Clone(active.ServiceIPs)
	if active.ServiceIPs == nil {
		active.ServiceIPs = make(map[string]string)
	}
	for _, key := range keys {
		value, ok := next.ServiceIPs[key]
		if !ok || !validOverride(value) {
			return "", ErrInvalidMappingConfig
		}
		active.ServiceIPs[key] = value
	}
	active.AkamaiCDNIP = next.AkamaiCDNIP
	active.SRVBlock = next.SRVBlock
	active.IPv6DomainFilter = next.IPv6DomainFilter
	out, err := config.RewriteMappingDocument(raw, &active)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrConfigUnavailable, err)
	}
	snap, err := buildMappingSnapshot(active, a.localIP)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrConfigUnavailable, err)
	}
	if err := replaceMappingFile(a.cfgPath, st, expectedRevision, out); err != nil {
		if errors.Is(err, ErrConfigConflict) {
			return "", err
		}
		return "", fmt.Errorf("%w: %w", ErrConfigUnavailable, err)
	}
	a.cfg = &active
	a.snap.Store(snap)
	a.log.Info("mapping settings updated")
	return configRevision(out), nil
}

func buildMappingSnapshot(cfg config.Config, localIP net.IP) (*dnssrv.Snapshot, error) {
	raw, err := os.ReadFile(cfg.HostFile)
	if os.IsNotExist(err) {
		cfg.HostFile = ""
		return dnssrv.BuildSnapshot(&cfg, localIP)
	}
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) {
		return nil, errors.New("Host.json must contain a JSON array")
	}
	// The snapshot builder must read the exact bytes that passed validation.
	copy, err := os.CreateTemp("", ".xboost-host-*.json")
	if err != nil {
		return nil, err
	}
	defer os.Remove(copy.Name())
	_, err = copy.Write(raw)
	if err := errors.Join(err, copy.Close()); err != nil {
		return nil, err
	}
	cfg.HostFile = copy.Name()
	return dnssrv.BuildSnapshot(&cfg, localIP)
}

func validOverride(v string) bool { return v == "" || net.ParseIP(v) != nil }

func configRevision(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func readMappingFile(path string) ([]byte, os.FileInfo, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !st.Mode().IsRegular() || st.Sys().(*syscall.Stat_t).Nlink != 1 {
		return nil, nil, errors.New("config is not a regular file with one link")
	}
	raw, err := io.ReadAll(f)
	return raw, st, err
}

func replaceMappingFile(path string, original os.FileInfo, revision string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".xboost-config-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	st, err := tmp.Stat()
	if err != nil {
		return err
	}
	owner := original.Sys().(*syscall.Stat_t)
	tmpOwner := st.Sys().(*syscall.Stat_t)
	if owner.Uid != tmpOwner.Uid || owner.Gid != tmpOwner.Gid {
		if err := tmp.Chown(int(owner.Uid), int(owner.Gid)); err != nil {
			return err
		}
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Chmod(original.Mode().Perm()); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	current, st, err := readMappingFile(path)
	if err != nil {
		return err
	}
	currentOwner := st.Sys().(*syscall.Stat_t)
	if !os.SameFile(original, st) || configRevision(current) != revision || st.Mode() != original.Mode() || currentOwner.Uid != owner.Uid || currentOwner.Gid != owner.Gid {
		return ErrConfigConflict
	}
	return os.Rename(tmp.Name(), path)
}
