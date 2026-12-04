package webui

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"xboost/internal/app"
	"xboost/internal/config"
)

const validSettings = `{"service_ips":{"XboxGlobal":"","XboxCn1":"192.0.2.41","XboxCn2":"","XboxApp":""},"akamai_cdn_ip":"","srv_block":true,"ipv6_domain_filter":false}`

func TestSettingsHTTP(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	cfg := config.Default()
	cfg.DNSEnabled = false
	cfg.HTTPEnabled = false
	cfg.Web.Password = testPassword
	cfg.HostFile = filepath.Join(dir, "Host.json")
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	a, err := app.New(path, cfg, slog.New(slog.DiscardHandler), "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	s := New(a, testAuthority, testPassword, false)
	s.RegisterSettings()
	request := func(method, path, auth, origin, version, contentType, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host = testAuthority
		for k, v := range map[string]string{"Authorization": auth, "Origin": origin, "If-Match": version, "Content-Type": contentType} {
			if v != "" {
				r.Header.Set(k, v)
			}
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		return w
	}
	get := request("GET", "/api/v1/settings", testAuth, "", "", "", "")
	ver := get.Header().Get("ETag")
	var view app.MappingConfig
	if get.Code != 200 || len(ver) != 66 || json.Unmarshal(get.Body.Bytes(), &view) != nil || len(view.ServiceIPs) != 4 || strings.Contains(get.Body.String(), "password") || strings.Contains(get.Body.String(), testAuth[7:]) || strings.Contains(get.Body.String(), testPassword) {
		t.Fatalf("unexpected GET: %d %q %s", get.Code, ver, get.Body.String())
	}
	if w := request("GET", "/api/v1/settings", "", "", "", "", ""); w.Code != 401 {
		t.Errorf("unauthenticated GET: %d", w.Code)
	}
	origin := "http://" + testAuthority
	cases := []struct {
		name, origin, version, ctype, body string
		code                               int
		kind                               string
	}{
		{"no origin", "", ver, "application/json", validSettings, 403, "forbidden_origin"},
		{"cross origin", "http://example.test", ver, "application/json", validSettings, 403, "forbidden_origin"},
		{"no revision", origin, "", "application/json", validSettings, 428, "missing_revision"},
		{"wildcard", origin, "*", "application/json", validSettings, 400, "invalid_config"},
		{"unknown field", origin, ver, "application/json", strings.Replace(validSettings, `"srv_block":true`, `"srv_block":true,"web":{"password":"other"}`, 1), 400, "invalid_config"},
		{"missing field", origin, ver, "application/json", strings.Replace(validSettings, `"srv_block":true,`, "", 1), 400, "invalid_config"},
		{"null flag", origin, ver, "application/json", strings.Replace(validSettings, `"srv_block":true`, `"srv_block":null`, 1), 400, "invalid_config"},
		{"null override", origin, ver, "application/json", strings.Replace(validSettings, `"XboxGlobal":""`, `"XboxGlobal":null`, 1), 400, "invalid_config"},
		{"duplicate field", origin, ver, "application/json", strings.Replace(validSettings, `"srv_block":true`, `"srv_block":true,"srv_block":false`, 1), 400, "invalid_config"},
		{"second value", origin, ver, "application/json", validSettings + "{}", 400, "invalid_config"},
		{"oversize", origin, ver, "application/json", validSettings + strings.Repeat(" ", 8192), 413, "body_too_large"},
		{"non-JSON", origin, ver, "text/plain", validSettings, 415, "unsupported_media_type"},
	}
	before, _ := os.ReadFile(path)
	snap := a.Snapshot()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := request("PUT", "/api/v1/settings", testAuth, c.origin, c.version, c.ctype, c.body)
			body, _ := io.ReadAll(w.Body)
			var failure map[string]string
			if w.Code != c.code || json.Unmarshal(body, &failure) != nil || len(failure) != 1 || failure["error"] != c.kind {
				t.Fatalf("got %d %s, want %d %s", w.Code, body, c.code, c.kind)
			}
			after, _ := os.ReadFile(path)
			if !bytes.Equal(before, after) || a.Snapshot() != snap {
				t.Fatal("failed request mutated config")
			}
		})
	}
	w := request("PUT", "/api/v1/settings", testAuth, origin, ver, "application/json", validSettings)
	newVer := w.Header().Get("ETag")
	if w.Code != 204 || len(newVer) != 66 || newVer == ver || w.Body.Len() != 0 {
		t.Fatalf("update returned %d %q %s", w.Code, newVer, w.Body.String())
	}
	w = request("PUT", "/api/v1/settings", testAuth, origin, ver, "application/json", validSettings)
	if w.Code != 409 {
		t.Fatalf("stale revision returned %d", w.Code)
	}
	if err := os.WriteFile(cfg.HostFile, []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	w = request("PUT", "/api/v1/settings", testAuth, origin, newVer, "application/json", validSettings)
	if w.Code != 503 || strings.Contains(w.Body.String(), dir) {
		t.Fatalf("Host.json failure: %d %s", w.Code, w.Body.String())
	}
	if w := request("GET", "/api/v1/status", testAuth, "", "", "", ""); w.Code != 200 {
		t.Errorf("status after bad config: %d", w.Code)
	}
}
