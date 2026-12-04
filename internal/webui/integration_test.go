package webui

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"
	"xboost/internal/app"
	"xboost/internal/config"
)

func TestWebUIEndToEnd(t *testing.T) {
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	dnsPort := udp.LocalAddr().(*net.UDPAddr).Port
	udp.Close()
	redir, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	redirAddr := redir.Addr().String()
	redirPort := redir.Addr().(*net.TCPAddr).Port
	redir.Close()
	web, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = web.Close() })
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	cfg := config.Default()
	cfg.ListeningIP = "127.0.0.1"
	cfg.UpstreamDNS = "127.0.0.1"
	cfg.Region = "zh-CN"
	cfg.DNSPort = dnsPort
	cfg.HTTPPort = redirPort
	cfg.HostFile = filepath.Join(dir, "Host.json")
	cfg.Web.Password = testPassword
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	a, err := app.New(path, cfg, slog.New(slog.DiscardHandler), "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	authority := web.Addr().String()
	s := New(a, authority, testPassword, false)
	s.RegisterSettings()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 2)
	go func() { done <- a.Run(ctx, dir) }()
	go func() { done <- s.Serve(ctx, web) }()
	t.Cleanup(func() {
		cancel()
		for range 2 {
			if err := <-done; err != nil {
				t.Error(err)
			}
		}
	})
	client := &http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	t.Cleanup(client.CloseIdleConnections)
	req := func(method, path, rev, body string) *http.Response {
		t.Helper()
		r, err := http.NewRequestWithContext(ctx, method, "http://"+authority+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", testAuth)
		r.Header.Set("Origin", "http://"+authority)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("If-Match", rev)
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	initial := req("GET", "/api/v1/settings", "", "")
	initial.Body.Close()
	if initial.StatusCode != 200 {
		t.Fatalf("settings GET: %d", initial.StatusCode)
	}
	put := req("PUT", "/api/v1/settings", initial.Header.Get("ETag"), validSettings)
	put.Body.Close()
	if put.StatusCode != 204 {
		t.Fatalf("settings PUT: %d", put.StatusCode)
	}
	q := new(dns.Msg)
	q.SetQuestion("assets1.xboxlive.cn.", dns.TypeA)
	answer, _, err := (&dns.Client{Timeout: time.Second}).Exchange(q, net.JoinHostPort("127.0.0.1", strconv.Itoa(dnsPort)))
	if err != nil {
		t.Fatal(err)
	}
	if len(answer.Answer) != 1 {
		t.Fatalf("unexpected DNS response: %s", answer)
	}
	aa, ok := answer.Answer[0].(*dns.A)
	if !ok || aa.A.String() != "192.0.2.41" {
		t.Fatalf("unexpected DNS response: %s", answer)
	}
	var moved *http.Response
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		redirect, err := http.NewRequest("GET", "http://"+redirAddr+"/some/path?q=1", nil)
		if err != nil {
			t.Fatal(err)
		}
		redirect.Host = "xvcf1.xboxlive.com"
		if moved, err = client.Do(redirect); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if moved == nil {
		t.Fatal("redirect listener did not start")
	}
	moved.Body.Close()
	if moved.StatusCode != 302 || moved.Header.Get("Location") != "http://assets1.xboxlive.cn/some/path?q=1" {
		t.Fatalf("redirect changed: %d %s", moved.StatusCode, moved.Header.Get("Location"))
	}
	status := req("GET", "/api/v1/status", "", "")
	defer status.Body.Close()
	var stats app.Status
	if err := json.NewDecoder(status.Body).Decode(&stats); err != nil || stats.DNSQueries < 1 || stats.HTTPRedirects < 1 {
		t.Fatalf("counts not updated: %+v, %v", stats, err)
	}
}
