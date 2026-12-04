package app

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/miekg/dns"
	"xboost/internal/config"
)

func newMappingApp(t *testing.T, runDNS bool) (*App, *config.Config, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	cfg := config.Default()
	cfg.HTTPEnabled = false
	cfg.DNSEnabled = runDNS
	cfg.ListeningIP = "127.0.0.1"
	cfg.UpstreamDNS = "127.0.0.1"
	cfg.Region = "en"
	cfg.HostFile = filepath.Join(dir, "Host.json")
	cfg.Web.Password = "test-only"
	if runDNS {
		ln, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		cfg.DNSPort = ln.LocalAddr().(*net.UDPAddr).Port
		ln.Close()
	}
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	a, err := New(path, cfg, slog.New(slog.DiscardHandler), "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if runDNS {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- a.dns.ListenAndServe(ctx) }()
		t.Cleanup(func() {
			cancel()
			if err := <-done; err != nil {
				t.Error(err)
			}
		})
	}
	return a, cfg, path
}

func TestUpdateMappingConfig(t *testing.T) {
	a, cfg, path := newMappingApp(t, true)
	next, rev, err := a.ReadMappingConfig()
	if err != nil {
		t.Fatal(err)
	}
	next.ServiceIPs["XboxCn1"] = "192.0.2.41"
	nextRev, err := a.UpdateMappingConfig(next, rev)
	if err != nil || nextRev == rev {
		t.Fatalf("update: revision %q, err %v", nextRev, err)
	}
	answer := dnsQuery(t, cfg.DNSPort, "assets1.xboxlive.cn.", dns.TypeA)
	if len(answer.Answer) != 1 {
		t.Fatalf("answers: %v", answer.Answer)
	}
	if aa, ok := answer.Answer[0].(*dns.A); !ok || aa.A.String() != "192.0.2.41" {
		t.Fatalf("answer: %v", answer.Answer)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	disk, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 || disk.Web != cfg.Web {
		t.Fatal("changed password config or permissions")
	}
	if err := os.WriteFile(cfg.HostFile, []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	next.ServiceIPs["XboxCn1"] = ""
	if _, err := a.UpdateMappingConfig(next, nextRev); err != nil {
		t.Fatal(err)
	}
	if ips, _ := a.Snapshot().Resolve("assets1.xboxlive.cn", "A"); len(ips) > 0 && ips[0].String() == "192.0.2.41" {
		t.Fatal("clear left the old override")
	}
}

func TestUpdateMappingConfigKeepsStateOnFailure(t *testing.T) {
	for _, caseName := range []string{"stale", "invalid IP", "bad Host.json", "null Host.json", "hard link", "public config"} {
		t.Run(caseName, func(t *testing.T) {
			a, cfg, path := newMappingApp(t, false)
			next, rev, err := a.ReadMappingConfig()
			if err != nil {
				t.Fatal(err)
			}
			next.ServiceIPs["XboxCn1"] = "192.0.2.41"
			want := ErrConfigUnavailable
			switch caseName {
			case "stale":
				disk, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, append(disk, []byte("\n# external edit\n")...), 0o600); err != nil {
					t.Fatal(err)
				}
				want = ErrConfigConflict
			case "invalid IP":
				next.ServiceIPs["XboxCn1"] = "not-an-ip"
				want = ErrInvalidMappingConfig
			case "bad Host.json":
				if err := os.WriteFile(cfg.HostFile, []byte("[broken"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "null Host.json":
				if err := os.WriteFile(cfg.HostFile, []byte(`[{"IsEnabled":true,"HostName":"custom.test","Ip":"192.0.2.17"}]`), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := a.Reload(); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(cfg.HostFile, []byte("null"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "hard link":
				if err := os.Link(path, path+".link"); err != nil {
					t.Fatal(err)
				}
			case "public config":
				if err := os.Chmod(path, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			snap := a.Snapshot()
			if _, err := a.UpdateMappingConfig(next, rev); !errors.Is(err, want) {
				t.Fatalf("error = %v, want %v", err, want)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if a.Snapshot() != snap || !bytes.Equal(before, after) {
				t.Fatal("failed save changed the snapshot or config")
			}
		})
	}
}

func TestUpdateMappingConfigConcurrentReload(t *testing.T) {
	a, _, _ := newMappingApp(t, false)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 12 {
				if err := a.Reload(); err != nil {
					t.Error(err)
				}
				_ = a.Status()
			}
		}()
	}
	for range 12 {
		next, rev, err := a.ReadMappingConfig()
		if err != nil {
			t.Error(err)
			break
		}
		next.SRVBlock = !next.SRVBlock
		if _, err := a.UpdateMappingConfig(next, rev); err != nil {
			t.Error(err)
			break
		}
	}
	wg.Wait()
}
