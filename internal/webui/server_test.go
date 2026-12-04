package webui

import (
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"xboost/internal/app"
	"xboost/internal/config"
)

const testAuthority = "127.0.0.1:29880"
const testPassword = "测试: only"

var testAuth = "Bearer " + base64.RawURLEncoding.EncodeToString([]byte(testPassword))

func testApp(t *testing.T) *app.App {
	t.Helper()
	cfg := config.Default()
	cfg.DNSEnabled, cfg.HTTPEnabled = false, false
	cfg.HostFile = ""
	a, err := app.New(filepath.Join(t.TempDir(), "config.yaml"), cfg, slog.New(slog.DiscardHandler), "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestEmbeddedBootstrapStylesheet(t *testing.T) {
	h := New(testApp(t), testAuthority, testPassword, false).Handler()
	load := func(path, host string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = host
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr
	}
	const path = "/bootstrap.min.css"
	page := load("/", testAuthority)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `rel="stylesheet" href="`+path+`"`) {
		t.Fatal("login page must load the local Bootstrap stylesheet")
	}
	if !strings.Contains(page.Header().Get("Content-Security-Policy"), "style-src 'self';") {
		t.Fatal("stylesheet policy must remain same-origin")
	}
	css := load(path, testAuthority)
	if css.Code != http.StatusOK || css.Header().Get("Content-Type") != "text/css; charset=utf-8" || !strings.Contains(css.Body.String(), "Bootstrap  v5.3.8") {
		t.Fatalf("embedded Bootstrap: status %d, Content-Type %q", css.Code, css.Header().Get("Content-Type"))
	}
	if got := load(path, "unexpected.invalid"); got.Code != http.StatusForbidden {
		t.Fatalf("unexpected Host served stylesheet with status %d", got.Code)
	}
}

func TestWebBoundary(t *testing.T) {
	a := testApp(t)
	h := New(a, testAuthority, testPassword, false).Handler()
	for _, c := range []struct {
		path, host, auth, site, cookie string
		want                           int
	}{
		{"/api/v1/status", testAuthority, "", "", "", 401},
		{"/api/v1/status?token=" + testAuth[7:], testAuthority, "", "", "", 401},
		{"/api/v1/status", testAuthority, "", "", "token=" + testAuth[7:], 401},
		{"/api/v1/status", "unexpected.invalid", testAuth, "", "", 403},
		{"/api/v1/status", testAuthority, testAuth, "cross-site", "", 403},
		{"/api/v1/status", testAuthority, testAuth, "same-site", "", 403},
		{"/api/v1/status", testAuthority, "Bearer d3Jvbmc", "same-origin", "", 401},
		{"/api/v1/status", testAuthority, testAuth, "same-origin", "", 200},
		{"/", "unexpected.invalid", "", "", "", 403},
		{"/", testAuthority, "", "", "", 200},
		{"/app.js", testAuthority, "", "", "", 200},
	} {
		req := httptest.NewRequest(http.MethodGet, c.path, nil)
		req.Host = c.host
		req.Header.Set("X-Forwarded-Host", testAuthority)
		req.Header.Set("Authorization", c.auth)
		req.Header.Set("Sec-Fetch-Site", c.site)
		req.Header.Set("Cookie", c.cookie)
		rr := httptest.NewRecorder()
		started := time.Now().UnixMilli()
		h.ServeHTTP(rr, req)
		if rr.Code != c.want {
			t.Errorf("%s: status = %d, want %d", strings.Split(c.path, "?")[0], rr.Code, c.want)
		}
		if rr.Header().Get("Cache-Control") != "no-store" || strings.Contains(rr.Body.String(), testAuth[7:]) || strings.Contains(rr.Body.String(), testPassword) {
			t.Error("response may expose private data")
		}
		if rr.Code == 401 && rr.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Error("missing Bearer challenge")
		}
		if c.path == "/" && rr.Code == 200 && strings.Contains(rr.Body.String(), "dns_queries_answered") {
			t.Error("public page exposes runtime data")
		}
		if c.path == "/api/v1/status" && rr.Code == 200 {
			stamp, err := strconv.ParseInt(rr.Header().Get("X-Xboost-Sample-Time"), 10, 64)
			if err != nil || stamp < started || stamp > time.Now().UnixMilli() {
				t.Errorf("invalid snapshot timestamp: %d (%v)", stamp, err)
			}
			var st app.Status
			if err := json.Unmarshal(rr.Body.Bytes(), &st); err != nil || !st.StartTime.Equal(a.Status().StartTime) || st.LocalIP != "127.0.0.1" || st.DNSEnabled || st.HTTPEnabled {
				t.Errorf("unexpected status: %v, %v", st, err)
			}
		}
	}
	for _, warn := range []bool{false, true} {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Host = testAuthority
		New(a, testAuthority, testPassword, warn).Handler().ServeHTTP(rr, req)
		if got := strings.Contains(rr.Body.String(), "可能被截获"); got != warn {
			t.Errorf("LAN warning = %v, want %v", got, warn)
		}
	}
}
