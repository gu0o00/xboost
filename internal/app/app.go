// Package app wires the DNS and HTTP servers around a shared, atomically
// swappable mapping snapshot. It is the seam a future web UI attaches to.
package app

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"xboost/internal/config"
	"xboost/internal/dnssrv"
	"xboost/internal/redir"
)

// Status is a snapshot of runtime state for the heartbeat file and the
// status command (future REST API returns the same struct as JSON).
type Status struct {
	StartTime       time.Time `json:"start_time"`
	DNSEnabled      bool      `json:"dns_enabled"`
	HTTPEnabled     bool      `json:"http_enabled"`
	UpstreamDNS     string    `json:"upstream_dns"`
	LocalIP         string    `json:"local_ip"`
	DNSQueries      int64     `json:"dns_queries_answered"`
	DNSRelayed      int64     `json:"dns_relayed"`
	DNSSRVBlocked   int64     `json:"dns_srv_blocked"`
	DNSAAAAFiltered int64     `json:"dns_aaaa_filtered"`
	DNSMalformed    int64     `json:"dns_malformed"`
	HTTPRedirects   int64     `json:"http_redirects"`
	HTTPNotFound    int64     `json:"http_not_found"`
}

// App owns the servers and the snapshot pointer.
type App struct {
	cfgPath  string
	configMu sync.Mutex
	cfg      *config.Config
	snap     atomic.Pointer[dnssrv.Snapshot]
	dns      *dnssrv.Server
	http     *redir.Server
	log      *slog.Logger
	localIP  net.IP
	start    time.Time
}

// New constructs the app and the servers from the loaded config.
func New(cfgPath string, cfg *config.Config, log *slog.Logger, advertiseIP string) (*App, error) {
	a := &App{cfgPath: cfgPath, cfg: cfg, log: log, start: time.Now()}

	if ip, err := detectLocalIP(); err == nil && ip != nil {
		a.localIP = ip
	}
	if advertiseIP != "" {
		ip := net.ParseIP(advertiseIP)
		if ip == nil {
			return nil, fmt.Errorf("--advertise-ip %q invalid", advertiseIP)
		}
		a.localIP = ip
	}
	if a.localIP == nil {
		a.localIP = net.IPv4(127, 0, 0, 1)
	}

	snap, err := dnssrv.BuildSnapshot(cfg, a.localIP)
	if err != nil {
		return nil, fmt.Errorf("build snapshot: %w", err)
	}
	a.snap.Store(snap)

	if cfg.DNSEnabled {
		upstream := dnssrv.DetectUpstream(cfg.UpstreamDNS, cfg.Region == "zh-CN")
		dohURL := ""
		if cfg.DoH.Enabled {
			dohURL = cfg.DoH.URL
		}
		s, err := dnssrv.New(cfg.ListeningIP, cfg.DNSPort)
		if err != nil {
			return nil, err
		}
		s.Provider = a
		s.Upstream = upstream
		s.DoHURL = dohURL
		s.Log = log
		a.dns = s
	}

	if cfg.HTTPEnabled {
		a.http = redir.New()
		a.http.Region = cfg.Region
		a.http.Log = log
	}
	return a, nil
}

// Snapshot implements dnssrv.SnapshotProvider.
func (a *App) Snapshot() *dnssrv.Snapshot { return a.snap.Load() }

// Reload re-reads the config and Host.json and swaps the snapshot atomically;
// on failure the old snapshot keeps serving.
func (a *App) Reload() error {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	return a.reload()
}

func (a *App) reload() error {
	cfg, err := config.Load(a.cfgPath)
	if err != nil {
		return err
	}
	snap, err := dnssrv.BuildSnapshot(cfg, a.localIP)
	if err != nil {
		return err
	}
	if a.http != nil && a.cfg.Region != cfg.Region {
		a.http.Region = cfg.Region
	}
	a.cfg = cfg
	a.snap.Store(snap)
	a.log.Info("reloaded", "hosts_v4", len(snap.IPv4Exact), "hosts_v6", len(snap.IPv6Exact))
	return nil
}

// Run starts all servers and blocks until ctx is done, writing the pidfile
// and heartbeat status.
func (a *App) Run(ctx context.Context, runDir string) error {
	a.configMu.Lock()
	cfg := a.cfg
	a.configMu.Unlock()
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return fmt.Errorf("create run dir: %w", err)
	}
	pidPath := runDir + "/xboost.pid"
	if err := os.WriteFile(pidPath, []byte(fmt.Sprintf("%d\n", os.Getpid())), 0o644); err != nil {
		return fmt.Errorf("write pidfile: %w", err)
	}
	defer os.Remove(pidPath)

	errCh := make(chan error, 2)
	if a.dns != nil {
		go func() { errCh <- a.dns.ListenAndServe(ctx) }()
	}
	if a.http != nil {
		go func() { errCh <- a.http.ListenAndServe(ctx, cfg.ListeningIP, cfg.HTTPPort) }()
	}

	statusPath := runDir + "/xboost.status.json"
	heartbeat := time.NewTicker(5 * time.Second)
	defer heartbeat.Stop()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-heartbeat.C:
				_ = os.WriteFile(statusPath, mustJSON(a.Status()), 0o644)
			}
		}
	}()

	a.log.Info("xboost running",
		"dns", cfg.DNSEnabled, "http", cfg.HTTPEnabled,
		"local_ip", a.localIP.String(), "region", cfg.Region)

	select {
	case <-ctx.Done():
		return nil
	case err := <-errCh:
		return err
	}
}

// Status builds the current status struct.
func (a *App) Status() Status {
	st := Status{
		StartTime:   a.start,
		DNSEnabled:  a.dns != nil,
		HTTPEnabled: a.http != nil,
		UpstreamDNS: "",
		LocalIP:     a.localIP.String(),
	}
	if a.dns != nil {
		st.UpstreamDNS = a.dns.Upstream.String()
		st.DNSQueries = a.dns.Stats.QueriesAnswered.Load()
		st.DNSRelayed = a.dns.Stats.Relayed.Load()
		st.DNSSRVBlocked = a.dns.Stats.SRVBlocked.Load()
		st.DNSAAAAFiltered = a.dns.Stats.AAAAFiltered.Load()
		st.DNSMalformed = a.dns.Stats.Malformed.Load()
	}
	if a.http != nil {
		st.HTTPRedirects = a.http.Stats.Redirects.Load()
		st.HTTPNotFound = a.http.Stats.NotFound.Load()
	}
	return st
}

// ApplyServiceIP sets a service IP override in the config file and reloads
// the running app (used by speedtest --apply and the future web UI).
func (a *App) ApplyServiceIP(key, ip string) error {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	cfg, err := config.Load(a.cfgPath)
	if err != nil {
		return err
	}
	if cfg.ServiceIPs == nil {
		cfg.ServiceIPs = map[string]string{}
	}
	cfg.ServiceIPs[key] = ip
	if err := cfg.Save(a.cfgPath); err != nil {
		return err
	}
	return a.reload()
}

// detectLocalIP finds the outbound interface IP (UDP dial trick).
func detectLocalIP() (net.IP, error) {
	conn, err := net.Dial("udp", "8.8.8.8:53")
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).IP, nil
}
