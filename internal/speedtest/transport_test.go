package speedtest

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"xboost/internal/ipdata"
)

// entryOf wraps an IP in an ipdata.Entry.
func entryOf(ip net.IP) ipdata.Entry {
	return ipdata.Entry{IP: ip, Location: "test"}
}

// TestPinnedTransportDialsPinnedIP verifies the speed-test primitive: the
// transport connects to the pinned IP (the test server's address) while the
// request URL host is a different name.
func TestPinnedTransportDialsPinnedIP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") == "" {
			t.Error("Range header missing")
		}
		_, _ = w.Write([]byte("x"))
	}))
	defer srv.Close()
	srvHost, srvPort := hostPort(t, srv.Listener.Addr().String())
	pinned := net.ParseIP(srvHost)
	if pinned == nil {
		t.Fatalf("parse %q", srvHost)
	}

	tr := PinnedTransport(pinned, srvPort, 2*time.Second)
	client := &http.Client{Transport: tr, Timeout: 2 * time.Second}

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://cdn.example.com/file", nil)
	req.Header.Set("Range", "bytes=0-0")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("pinned request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status %d", resp.StatusCode)
	}
}

// TestRunnerMeasuresSpeed runs the Runner against a local httptest server
// and checks the speed math.
func TestRunnerMeasuresSpeed(t *testing.T) {
	payload := make([]byte, 2*1024*1024) // 2 MiB
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	srvHost, srvPort := hostPort(t, srv.Listener.Addr().String())
	ip := net.ParseIP(srvHost)

	r := &Runner{
		Entries: []ipdata.Entry{entryOf(ip)},
		URL:     "http://cdn.example.com/file",
		Timeout: 5 * time.Second,
	}
	// override the hardcoded :80 in measureOne via the URL port trick:
	// httptest listens on a random port, so remap the URL to use it.
	r.URL = "http://cdn.example.com:" + fmt.Sprint(srvPort) + "/file"
	results := r.Run(context.Background())
	if len(results) != 1 {
		t.Fatalf("results = %d", len(results))
	}
	res := results[0]
	if res.Err != nil {
		t.Fatalf("err: %v", res.Err)
	}
	if res.Bytes < int64(len(payload)) {
		t.Errorf("bytes = %d want >= %d", res.Bytes, len(payload))
	}
	if res.SpeedMiBPS <= 0 {
		t.Errorf("speed = %f want > 0", res.SpeedMiBPS)
	}
}

func hostPort(t *testing.T, addr string) (string, int) {
	t.Helper()
	h, pStr, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	var p int
	if _, err := fmt.Sscanf(pStr, "%d", &p); err != nil {
		t.Fatal(err)
	}
	return h, p
}
