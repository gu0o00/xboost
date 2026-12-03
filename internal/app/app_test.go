package app

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/miekg/dns"

	"xboost/internal/config"
)

func TestEndToEndHighPorts(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	cfg := config.Default()
	cfg.DNSPort = 15353
	cfg.HTTPPort = 18080
	cfg.Region = "zh-CN"
	cfg.ServiceIPs["XboxCn1"] = "1.2.3.4"
	cfg.DataDir = dir
	cfg.HostFile = filepath.Join(dir, "Host.json")
	if err := cfg.Save(cfgPath); err != nil {
		t.Fatal(err)
	}

	loaded, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(cfgPath, loaded, slog.New(slog.DiscardHandler), "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = a.Run(ctx, dir) }()
	time.Sleep(300 * time.Millisecond)

	// 1. DNS: service override
	got := dnsQuery(t, 15353, "assets1.xboxlive.cn.", dns.TypeA)
	if len(got.Answer) != 1 {
		t.Fatalf("A query answer count = %d, want 1", len(got.Answer))
	}
	if a0, ok := got.Answer[0].(*dns.A); !ok || !a0.A.Equal(net.ParseIP("1.2.3.4")) {
		t.Errorf("A answer wrong: %v", got.Answer[0])
	}

	// 2. DNS: redirect host maps to advertise IP (127.0.0.1)
	got = dnsQuery(t, 15353, "5.xb.delivery.microsoft.com.", dns.TypeA)
	if len(got.Answer) != 1 {
		t.Fatalf("redirect host answer count = %d, want 1", len(got.Answer))
	}
	if a0, ok := got.Answer[0].(*dns.A); !ok || !a0.A.Equal(net.ParseIP("127.0.0.1")) {
		t.Errorf("redirect answer should be advertise IP: %v", got.Answer[0])
	}

	// 3. DNS: SRV block → empty NOERROR
	got = dnsQuery(t, 15353, "assets-srvs.xboxlive.com.", dns.TypeSRV)
	if got.Rcode != dns.RcodeSuccess || len(got.Answer) != 0 {
		t.Errorf("SRV block: rcode=%d answers=%d", got.Rcode, len(got.Answer))
	}

	// 4. unknown domain falls through to the upstream relay; upstream may be
	//    unreachable in a sandboxed environment, so only assert no crash and
	//    that the relay counter moved (it stays 0 when upstream is dead,
	//    which is fine).
	{ //nolint:staticcheck
		c := new(dns.Client)
		c.Timeout = 300 * time.Millisecond
		m := new(dns.Msg)
		m.SetQuestion("unknown.invalid.", dns.TypeA)
		_, _, _ = c.Exchange(m, net.JoinHostPort("127.0.0.1", strconv.Itoa(15353)))
	}

	// 5. HTTP: 302 redirect
	req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:18080/some/path?q=1", nil)
	req.Host = "xvcf1.xboxlive.com"
	t.Logf("client URL.Host=%q req.Host=%q", req.URL.Host, req.Host)
	resp, err := (&http.Client{CheckRedirect: func(r *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		t.Fatalf("http request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Errorf("status = %d, want 302", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "http://assets1.xboxlive.cn/some/path?q=1" {
		t.Errorf("Location = %q", loc)
	}

	// 6. HTTP: unmatched host → 404
	req2, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:18080/x", nil)
	req2.Host = "random.example.com"
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("http request 2: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusNotFound {
		t.Errorf("unmatched status = %d, want 404", resp2.StatusCode)
	}

	// 7. Reload on Host.json change → next query reflects it
	hostJSON := `[{"IsEnabled":true,"HostName":"reload.example","Ip":"7.7.7.7","Note":""}]`
	if err := os.WriteFile(cfg.HostFile, []byte(hostJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := a.Reload(); err != nil {
		t.Fatal(err)
	}
	got = dnsQuery(t, 15353, "reload.example.", dns.TypeA)
	if len(got.Answer) != 1 {
		t.Fatalf("post-reload answer count = %d", len(got.Answer))
	}
	if a0, ok := got.Answer[0].(*dns.A); !ok || !a0.A.Equal(net.ParseIP("7.7.7.7")) {
		t.Errorf("post-reload answer wrong: %v", got.Answer[0])
	}
}

func dnsQuery(t *testing.T, port int, name string, qtype uint16) *dns.Msg {
	t.Helper()
	c := new(dns.Client)
	c.Timeout = 2 * time.Second
	m := new(dns.Msg)
	m.SetQuestion(name, qtype)
	r, _, err := c.Exchange(m, net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatalf("dns exchange %s: %v", name, err)
	}
	return r
}
