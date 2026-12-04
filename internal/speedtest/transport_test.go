package speedtest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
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

func TestRunnerLimitedDownload(t *testing.T) {
	const limit = 2 << 20
	payload := bytes.Repeat([]byte("x"), 3<<20)
	var redirected atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/file":
			if got := r.Header.Get("Range"); got != "bytes=0-2097151" {
				t.Errorf("unexpected Range: %q", got)
			}
			_, _ = w.Write(payload)
		case "/redirect":
			http.Redirect(w, r, "/followed", http.StatusFound)
		case "/followed":
			redirected.Add(1)
			_, _ = io.WriteString(w, "unexpected")
		}
	}))
	defer srv.Close()
	host, port := hostPort(t, srv.Listener.Addr().String())
	r := Runner{Entries: []ipdata.Entry{entryOf(net.ParseIP(host))}, Timeout: time.Second, RangeMB: 2}
	r.URL = fmt.Sprintf("http://cdn.example.test:%d/file", port)
	got := r.RunLimited(context.Background(), limit)
	if len(got) != 1 || got[0].Err != nil || got[0].Bytes != limit || got[0].SpeedMiBPS <= 0 {
		t.Fatalf("limited body = %+v", got)
	}
	r.URL = fmt.Sprintf("http://cdn.example.test:%d/redirect", port)
	got = r.RunLimited(context.Background(), limit)
	if len(got) != 1 || got[0].Err == nil || redirected.Load() != 0 {
		t.Fatalf("redirect was measured: %+v, %d follows", got, redirected.Load())
	}
}

func TestRunnerLimitedWithoutICMP(t *testing.T) {
	listener, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("no IPv6 loopback: %v", err)
	}
	srv := &httptest.Server{Listener: listener, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })}}
	srv.Start()
	defer srv.Close()
	_, port := hostPort(t, srv.Listener.Addr().String())
	r := Runner{Entries: []ipdata.Entry{entryOf(net.IPv6loopback)}, URL: fmt.Sprintf("http://cdn.example.test:%d/file", port), Timeout: time.Second}
	got := r.RunLimited(context.Background(), 2<<20)
	if len(got) != 1 || got[0].Err != nil || got[0].Bytes != 2 || got[0].RTT != 0 || got[0].TTL != 0 {
		t.Fatalf("HTTP-only measurement: %+v", got)
	}
}

func TestRunnerLimitedCancellation(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)
	host, port := hostPort(t, srv.Listener.Addr().String())
	entry := entryOf(net.ParseIP(host))
	r := Runner{Entries: []ipdata.Entry{entry, entry, entry}, URL: fmt.Sprintf("http://cdn.example.test:%d/file", port), Timeout: 5 * time.Second, Concurrency: 1}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); r.RunLimited(ctx, 2<<20) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first measurement did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("cancellation did not stop the runner")
	}
	if calls.Load() != 1 {
		t.Fatalf("started %d HTTP probes despite cancellation", calls.Load())
	}
}

func TestLimitedProbeWaitsForDialCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started, cancelled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		close(started)
		<-ctx.Done()
		close(cancelled)
		<-release
		return nil, ctx.Err()
	}}
	finish := bindProbeDial(ctx, tr)
	returned, finished := make(chan struct{}), make(chan struct{})
	go func() {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://fixture.test/probe", nil)
		_, _ = (&http.Client{Transport: tr}).Do(req)
		close(returned)
		finish()
		close(finished)
	}()
	for _, stage := range []struct {
		ch   <-chan struct{}
		name string
	}{{started, "dial started"}} {
		select {
		case <-stage.ch:
		case <-time.After(time.Second):
			t.Fatal(stage.name)
		}
	}
	cancel()
	for _, stage := range []struct {
		ch   <-chan struct{}
		name string
	}{{returned, "HTTP request did not cancel"}, {cancelled, "transport dial did not inherit cancellation"}} {
		select {
		case <-stage.ch:
		case <-time.After(time.Second):
			t.Fatal(stage.name)
		}
	}
	select {
	case <-finished:
		t.Fatal("probe finished before its dial exited")
	case <-time.After(25 * time.Millisecond):
	}
	close(release)
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("probe did not release its dial")
	}
}

func TestRunLimitedProgressBeforeCompletion(t *testing.T) {
	release := make(chan struct{})
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if calls.Add(1) == 1 {
			select {
			case <-release:
			case <-req.Context().Done():
				return
			}
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	defer close(release)
	host, port := hostPort(t, srv.Listener.Addr().String())
	r := Runner{Entries: []ipdata.Entry{entryOf(net.ParseIP(host)), entryOf(net.ParseIP(host))}, URL: fmt.Sprintf("http://cdn.example.test:%d/file", port), Concurrency: 2, Timeout: 3 * time.Second}
	events := make(chan ProbeEvent, 4)
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { r.RunLimitedProgress(ctx, 2<<20, func(event ProbeEvent) { events <- event }); close(done) }()
	var completed ProbeEvent
	for completed.Result == nil {
		select {
		case completed = <-events:
		case <-time.After(time.Second):
			t.Fatal("fast result did not arrive during the slow probe")
		}
	}
	if completed.Result.Err != nil || completed.Result.Bytes != 2 {
		t.Fatalf("unexpected result %+v", completed.Result)
	}
	select {
	case <-done:
		t.Fatal("runner finished while a probe was held")
	default:
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("runner did not cancel")
	}
	counts := map[int]int{completed.Index: 1}
	for len(events) > 0 {
		e := <-events
		if e.Result != nil {
			counts[e.Index]++
		}
	}
	if counts[0] != 1 || counts[1] != 1 {
		t.Fatalf("duplicate or missing results: %v", counts)
	}
}

func TestRunLimitedProgressSerialTimeout(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			<-r.Context().Done()
			return
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	host, port := hostPort(t, srv.Listener.Addr().String())
	r := Runner{Entries: []ipdata.Entry{entryOf(net.ParseIP(host)), entryOf(net.ParseIP(host))}, URL: fmt.Sprintf("http://cdn.example.test:%d/file", port), Concurrency: 1, Timeout: 175 * time.Millisecond}
	var events []ProbeEvent
	r.RunLimitedProgress(context.Background(), 2<<20, func(event ProbeEvent) { events = append(events, event) })
	if len(events) != 4 || events[0].Index != 0 || events[0].Result != nil || events[1].Result == nil || !errors.Is(events[1].Result.Err, context.DeadlineExceeded) ||
		events[2].Index != 1 || events[2].Result != nil || events[3].Result == nil || events[3].Result.Err != nil || events[3].Result.Bytes != 2 {
		t.Fatalf("serial timeout/success sequence: %+v", events)
	}
}

type probeReaderFunc func([]byte) (int, error)

func (f probeReaderFunc) Read(p []byte) (int, error) { return f(p) }

func TestProbeBodyDeadlineBoundary(t *testing.T) {
	for _, tc := range []struct {
		name    string
		limit   int64
		data    string
		readErr error
		wantErr error
	}{
		{"reached limit", 4, "data", nil, nil},
		{"reached EOF", 8, "data", io.EOF, nil},
		{"truncated at deadline", 8, "data", io.ErrUnexpectedEOF, context.DeadlineExceeded},
		{"partial read at deadline", 8, "data", nil, context.DeadlineExceeded},
		{"empty EOF", 8, "", io.EOF, io.ErrUnexpectedEOF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
			defer cancel()
			reader := probeReaderFunc(func(p []byte) (int, error) {
				<-ctx.Done()
				return copy(p, tc.data), tc.readErr
			})
			got, err := readProbeBody(ctx, reader, tc.limit)
			if got != int64(len(tc.data)) || !errors.Is(err, tc.wantErr) {
				t.Fatalf("read %d bytes, err %v; want %d, %v", got, err, len(tc.data), tc.wantErr)
			}
		})
	}
	got, err := readProbeBody(context.Background(), probeReaderFunc(func(p []byte) (int, error) {
		return copy(p, "data"), io.ErrUnexpectedEOF
	}), 8)
	if got != 4 || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated response without deadline: %d bytes, %v", got, err)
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
