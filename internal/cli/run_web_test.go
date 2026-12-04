package cli

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"xboost/internal/config"
)

func TestWebPasswordConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("web:\n  password: \"测试: only\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Web.Password != "测试: only" {
		t.Fatal("password was not loaded")
	}
	if _, _, err := prepareWeb(cfg.Web, path); err != nil {
		t.Fatal(err)
	}
	for _, password := range []string{"", "    ", "test\nsecret"} {
		w := cfg.Web
		w.Password = password
		if _, _, err := prepareWeb(w, path); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("unsafe password accepted or exposed")
		}
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := prepareWeb(cfg.Web, path); err == nil {
		t.Fatal("public config accepted")
	}
}

func TestPrepareWebHTTP(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("web:\n  password: test-only\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := config.Web{Bind: "0.0.0.0", Port: 29880, Password: "test-only"}
	for _, host := range []string{"", "0.0.0.0", "example.test:29880", "example.test/", "*", "-example.test"} {
		w.Host = host
		if _, _, err := prepareWeb(w, path); err == nil {
			t.Errorf("invalid Host %q accepted", host)
		}
	}
	w.Host = "xboost.test"
	addr, host, err := prepareWeb(w, path)
	if err != nil || addr != "0.0.0.0:29880" || host != "xboost.test:29880" {
		t.Fatalf("prepareWeb = %q, %q, %v", addr, host, err)
	}
}

func TestLANWarningAtErrorLogLevel(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelError}))
	warnWebExposure(context.Background(), logger, &output)
	if !strings.Contains(output.String(), "plaintext HTTP") {
		t.Fatal("LAN startup warning was hidden by log level")
	}
}

func TestWebDisabledByDefault(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	cfg := config.Default()
	cfg.DNSEnabled = false
	cfg.HTTPEnabled = false
	cfg.HostFile = ""
	cfg.Web.Port = port
	cfg.Web.Password = "test-only"
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	for _, web := range []bool{false, true} {
		runDir := filepath.Join(dir, strconv.FormatBool(web))
		cmd := NewRoot()
		args := []string{"run", "-c", path, "--run-dir", runDir, "--advertise-ip", "127.0.0.1"}
		if web {
			args = append(args, "--web")
		}
		cmd.SetArgs(args)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		err := cmd.ExecuteContext(ctx)
		if web {
			if err == nil || !strings.Contains(err.Error(), "listen for WebUI") {
				t.Fatalf("occupied port: %v", err)
			}
			if _, err := os.Stat(runDir); !os.IsNotExist(err) {
				t.Fatalf("app started after Web bind failed: %v", err)
			}
		} else if err != nil {
			t.Fatalf("disabled Web affected startup: %v", err)
		}
	}
}
