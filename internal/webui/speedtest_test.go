package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"xboost/internal/app"
	"xboost/internal/config"
	"xboost/internal/ipdata"
	"xboost/internal/speedtest"
)

const startGlobal = `{"service":"XboxGlobal","region":"","expected_count":2}`

func TestSpeedtestProgressCursor(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := make(chan struct{}, 2)
	finish := make(chan struct{})
	jobs := newSpeedtestJobs(ctx, candidateFixture, func(ctx context.Context, run speedtestRun, emit func(speedtest.ProbeEvent)) {
		emit(speedtest.ProbeEvent{Index: 0})
		emit(speedtest.ProbeEvent{Index: 1})
		result := speedtest.Result{IP: run.Entries[1].IP, Bytes: 10, SpeedMiBPS: 5}
		emit(speedtest.ProbeEvent{Index: 1, Result: &result})
		first <- struct{}{}
		select {
		case <-ctx.Done():
			return
		case <-finish:
		}
		result = speedtest.Result{IP: run.Entries[0].IP, Err: context.DeadlineExceeded}
		emit(speedtest.ProbeEvent{Index: 0, Result: &result})
	})
	s := New(testApp(t), testAuthority, testPassword, false)
	s.registerSpeedtests(jobs)
	job := speedtestReply(t, callSpeedtest(s, "POST", "", startGlobal, ""), 202)
	select {
	case <-first:
	case <-time.After(time.Second):
		t.Fatal("first measurement missing")
	}
	progress := speedtestReply(t, callSpeedtest(s, "GET", "/current", "", ""), 200)
	if progress.State != "running" || progress.Completed != 1 || progress.Succeeded != 1 || progress.Queued != 0 || len(progress.Active) != 1 || progress.Active[0].ID != 1 || len(progress.Results) != 1 || progress.Results[0].ID != 2 || progress.NextCursor != 1 {
		t.Fatalf("early progress: %+v", progress)
	}
	cursor := "/current?job_id=" + job.ID + "&after=1"
	if got := speedtestReply(t, callSpeedtest(s, "GET", cursor, "", ""), 200); len(got.Results) != 0 || got.NextCursor != 1 {
		t.Fatalf("duplicate rows: %+v", got)
	}
	close(finish)
	waitSpeedtest(t, s, "completed")
	if got := speedtestReply(t, callSpeedtest(s, "GET", cursor, "", ""), 200); len(got.Results) != 1 || got.Results[0].ID != 1 || got.Results[0].Error == nil || *got.Results[0].Error != "timeout" || got.Failed != 1 || got.NextCursor != 2 {
		t.Fatalf("missed later result: %+v", got)
	}
	next := speedtestReply(t, callSpeedtest(s, "POST", "", startGlobal, ""), 202)
	waitSpeedtest(t, s, "completed")
	if got := speedtestReply(t, callSpeedtest(s, "GET", cursor, "", ""), 200); got.ID != next.ID || len(got.Results) != 2 {
		t.Fatalf("stale cursor was not reset: %+v", got)
	}
}

func TestSpeedtestProgressCancelAndApply(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	first, stopped, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer close(release)
	jobs := newSpeedtestJobs(ctx, candidateFixture, func(ctx context.Context, run speedtestRun, emit func(speedtest.ProbeEvent)) {
		emit(speedtest.ProbeEvent{Index: 0})
		measured := speedtest.Result{IP: run.Entries[0].IP, Bytes: 10, SpeedMiBPS: 5}
		emit(speedtest.ProbeEvent{Index: 0, Result: &measured})
		emit(speedtest.ProbeEvent{Index: 1})
		close(first)
		<-ctx.Done()
		close(stopped)
		<-release
		result := speedtest.Result{IP: run.Entries[1].IP, Err: context.Canceled}
		emit(speedtest.ProbeEvent{Index: 1, Result: &result})
	})
	s := New(testApp(t), testAuthority, testPassword, false)
	s.registerSpeedtests(jobs)
	job := speedtestReply(t, callSpeedtest(s, "POST", "", startGlobal, ""), 202)
	select {
	case <-first:
	case <-time.After(time.Second):
		t.Fatal("first result missing")
	}
	checkApply := func() {
		t.Helper()
		w := callSpeedtest(s, "POST", "/"+job.ID+"/apply", `{"result_id":1}`, `"`+strings.Repeat("a", 64)+`"`)
		if w.Code != 422 {
			t.Fatalf("apply before successful completion: %d %s", w.Code, w.Body)
		}
	}
	checkApply()
	if w := callSpeedtest(s, "DELETE", "/"+job.ID, "", ""); w.Code != 202 {
		t.Fatal(w.Code)
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("worker was not cancelled")
	}
	if w := callSpeedtest(s, "POST", "", startGlobal, ""); w.Code != 409 {
		t.Fatalf("released busy slot during cleanup: %d", w.Code)
	}
	select {
	case release <- struct{}{}:
	case <-time.After(time.Second):
		t.Fatal("worker did not wait for cleanup")
	}
	cancelled := waitSpeedtest(t, s, "cancelled")
	if cancelled.Untested != 1 || cancelled.Completed != 1 || cancelled.Failed != 0 || cancelled.Queued != 0 || len(cancelled.Active) != 0 || len(cancelled.Results) != 1 || cancelled.Results[0].ID != 1 {
		t.Fatalf("cancelled progress: %+v", cancelled)
	}
	checkApply()
}

func TestSpeedtestCandidateConfirmation(t *testing.T) {
	var count atomic.Int32
	count.Store(30)
	var calls atomic.Int32
	seen := make(chan speedtestRun, 1)
	load := func(_ speedtest.Profile, _ speedtest.CandidateFilters) ([]ipdata.Entry, error) {
		return make([]ipdata.Entry, int(count.Load())), nil
	}
	measure := func(ctx context.Context, run speedtestRun, _ func(speedtest.ProbeEvent)) {
		if _, ok := ctx.Deadline(); ok {
			t.Error("injected blanket job deadline")
		}
		calls.Add(1)
		seen <- run
	}
	s := New(testApp(t), testAuthority, testPassword, false)
	s.registerSpeedtests(newSpeedtestJobs(context.Background(), load, measure))
	get := func(want int) {
		t.Helper()
		rr := callSpeedtest(s, "GET", "/candidates?service=XboxCn1&carrier=telecom&region=hk", "", "")
		var body struct {
			Count int   `json:"count"`
			Max   int64 `json:"max_body_bytes"`
		}
		if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &body) != nil || body.Count != want || body.Max != int64(want)*(2<<20) {
			t.Fatalf("candidate preview %d %s", rr.Code, rr.Body)
		}
	}
	start := func(expected int) *httptest.ResponseRecorder {
		return callSpeedtest(s, "POST", "", fmt.Sprintf(`{"service":"XboxCn1","carrier":"telecom","region":"hk","expected_count":%d}`, expected), "")
	}
	get(30)
	count.Store(31)
	if rr := start(30); rr.Code != 409 || !strings.Contains(rr.Body.String(), "candidates_changed") {
		t.Fatalf("old confirmation %d %s", rr.Code, rr.Body)
	}
	count.Store(0)
	get(0)
	if rr := start(31); rr.Code != 422 || !strings.Contains(rr.Body.String(), "no_candidates") {
		t.Fatalf("empty %d %s", rr.Code, rr.Body)
	}
	if calls.Load() != 0 {
		t.Fatal("preview or rejected request launched a probe")
	}
	count.Store(31)
	job := speedtestReply(t, start(31), 202)
	if job.Total != 31 || job.Carrier != "telecom" || job.Region != "hk" {
		t.Fatalf("wrong confirmation: %+v", job)
	}
	select {
	case run := <-seen:
		if len(run.Entries) != 31 {
			t.Fatalf("filtered to %d", len(run.Entries))
		}
	case <-time.After(time.Second):
		t.Fatal("measurement not started")
	}
}

func TestSpeedtestExecutionOptions(t *testing.T) {
	seen := make(chan speedtestOptions, 2)
	s := New(testApp(t), testAuthority, testPassword, false)
	s.registerSpeedtests(newSpeedtestJobs(context.Background(), candidateFixture, func(_ context.Context, run speedtestRun, _ func(speedtest.ProbeEvent)) { seen <- run.Options }))
	for _, parts := range []string{`"concurrency":0`, `"concurrency":5`, `"timeout_seconds":0`, `"timeout_seconds":31`, `"concurrency":2.5`, `"timeout_seconds":"6"`, `"concurrency":null`, `"timeout_seconds":null`} {
		body := fmt.Sprintf(`{"service":"XboxGlobal","expected_count":2,%s}`, parts)
		if rr := callSpeedtest(s, "POST", "", body, ""); rr.Code != 400 {
			t.Fatalf("invalid parameters %s: %d %s", parts, rr.Code, rr.Body)
		}
	}
	if len(seen) != 0 {
		t.Fatal("invalid parameters started measurement")
	}
	for _, c := range []struct {
		body                 string
		concurrency, timeout int
	}{
		{startGlobal, 2, 6},
		{`{"service":"XboxGlobal","expected_count":2,"concurrency":1,"timeout_seconds":15}`, 1, 15},
	} {
		job := speedtestReply(t, callSpeedtest(s, "POST", "", c.body, ""), 202)
		waitSpeedtest(t, s, "completed")
		select {
		case opts := <-seen:
			if opts.Concurrency != c.concurrency || opts.TimeoutSeconds != c.timeout || job.Concurrency != c.concurrency || job.TimeoutSeconds != c.timeout {
				t.Fatalf("job %+v, worker %+v", job, opts)
			}
		default:
			t.Fatal("worker did not receive parameters")
		}
	}
}

func speedtestRequest(ctx context.Context, s *Server, method, path, body, revision, origin, auth string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(ctx, method, "/api/v1/speedtests"+path, strings.NewReader(body))
	req.Host = testAuthority
	req.Header.Set("Content-Type", "application/json")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if revision != "" {
		req.Header.Set("If-Match", revision)
	}
	rr := httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, req)
	return rr
}

func callSpeedtest(s *Server, method, path, body, revision string) *httptest.ResponseRecorder {
	return speedtestRequest(context.Background(), s, method, path, body, revision, "http://"+testAuthority, testAuth)
}

func speedtestReply(t *testing.T, rr *httptest.ResponseRecorder, code int) *speedtestJob {
	t.Helper()
	if rr.Code != code {
		t.Fatalf("speedtest response: %d %s, want %d", rr.Code, rr.Body, code)
	}
	var body struct {
		Job *speedtestJob `json:"job"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Job
}

func waitSpeedtest(t *testing.T, s *Server, state string) *speedtestJob {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		got := speedtestReply(t, callSpeedtest(s, "GET", "/current", "", ""), 200)
		if got != nil && got.State == state {
			return got
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("job never reached %q", state)
	return nil
}

func candidateFixture(_ speedtest.Profile, _ speedtest.CandidateFilters) ([]ipdata.Entry, error) {
	return []ipdata.Entry{{IP: net.ParseIP("192.0.2.40")}, {IP: net.ParseIP("192.0.2.41")}}, nil
}

func TestSpeedtestJobLifecycle(t *testing.T) {
	parent, stop := context.WithCancel(context.Background())
	defer stop()
	stopped := make(chan struct{}, 2)
	release := make(chan struct{}, 2)
	var loads atomic.Int32
	load := func(p speedtest.Profile, filters speedtest.CandidateFilters) ([]ipdata.Entry, error) {
		loads.Add(1)
		if p.ID != "Akamai" || p.List != "AkamaiV2" {
			t.Errorf("unexpected global profile %+v", p)
		}
		return candidateFixture(p, filters)
	}
	jobs := newSpeedtestJobs(parent, load, func(ctx context.Context, _ speedtestRun, _ func(speedtest.ProbeEvent)) {
		<-ctx.Done()
		stopped <- struct{}{}
		<-release
	})
	defer func() { stop(); close(release) }()
	s := New(testApp(t), testAuthority, testPassword, false)
	s.registerSpeedtests(jobs)
	if got := speedtestReply(t, callSpeedtest(s, "GET", "/current", "", ""), 200); got != nil {
		t.Fatal("unexpected initial job")
	}
	ctx, disconnect := context.WithCancel(parent)
	defer disconnect()
	current := speedtestReply(t, speedtestRequest(ctx, s, "POST", "", startGlobal, "", "http://"+testAuthority, testAuth), 202)
	disconnect()
	if current == nil || current.ID == "" || current.State != "running" || current.Total != 2 {
		t.Fatalf("new job: %+v", current)
	}
	if got := speedtestReply(t, callSpeedtest(s, "GET", "/current", "", ""), 200); got == nil || got.State != "running" {
		t.Fatalf("request disconnect stopped the job: %+v", got)
	}
	if w := callSpeedtest(s, "POST", "", startGlobal, ""); w.Code != 409 {
		t.Fatalf("parallel start: %d", w.Code)
	}
	if w := callSpeedtest(s, "DELETE", "/"+current.ID, "", ""); w.Code != 202 {
		t.Fatalf("cancel: %d %s", w.Code, w.Body)
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("job context not cancelled")
	}
	waitSpeedtest(t, s, "cancelling")
	if w := callSpeedtest(s, "POST", "", startGlobal, ""); w.Code != 409 || loads.Load() != 1 {
		t.Fatalf("slot released before cancellation finished: %d, loads %d", w.Code, loads.Load())
	}
	release <- struct{}{}
	waitSpeedtest(t, s, "cancelled")
	if next := speedtestReply(t, callSpeedtest(s, "POST", "", startGlobal, ""), 202); next.ID == current.ID {
		t.Fatal("job ID reused")
	}
	if w := callSpeedtest(s, "DELETE", "/"+current.ID, "", ""); w.Code != 404 {
		t.Fatalf("old job cancel: %d", w.Code)
	}
	stop()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("job outlived daemon context")
	}
	release <- struct{}{}
	waitSpeedtest(t, s, "cancelled")
}

func TestSpeedtestAccess(t *testing.T) {
	var probes atomic.Int32
	load := func(p speedtest.Profile, filters speedtest.CandidateFilters) ([]ipdata.Entry, error) {
		return speedtest.WebCandidates(&ipdata.List{Name: p.List, Entries: []ipdata.Entry{{IP: net.ParseIP("1.2.3.4"), Location: "电信"}}}, filters)
	}
	jobs := newSpeedtestJobs(context.Background(), load, func(context.Context, speedtestRun, func(speedtest.ProbeEvent)) { probes.Add(1) })
	s := New(testApp(t), testAuthority, testPassword, false)
	s.registerSpeedtests(jobs)
	for _, c := range []struct {
		name, body, origin, auth, key string
		code                          int
	}{
		{"auth", startGlobal, "http://" + testAuthority, "", "", 401},
		{"origin", startGlobal, "http://app.example.test", testAuth, "forbidden_origin", 403},
		{"missing origin", startGlobal, "", testAuth, "forbidden_origin", 403},
		{"raw ip", `{"service":"XboxGlobal","ip":"127.0.0.1"}`, "http://" + testAuthority, testAuth, "invalid_request", 400},
		{"raw url", `{"service":"XboxGlobal","url":"example.test"}`, "http://" + testAuthority, testAuth, "invalid_request", 400},
		{"target", `{"service":"XboxGlobal","target":"XboxApp"}`, "http://" + testAuthority, testAuth, "invalid_request", 400},
		{"unsupported", `{"service":"XboxApp","expected_count":1}`, "http://" + testAuthority, testAuth, "benchmark_unavailable", 422},
		{"unknown", `{"service":"Akamai"}`, "http://" + testAuthority, testAuth, "invalid_request", 400},
		{"unknown region", `{"service":"XboxGlobal","region":"other","expected_count":1}`, "http://" + testAuthority, testAuth, "invalid_request", 400},
		{"empty region", `{"service":"XboxGlobal","region":"hk","expected_count":1}`, "http://" + testAuthority, testAuth, "no_candidates", 422},
		{"oversize", startGlobal + strings.Repeat(" ", 2048), "http://" + testAuthority, testAuth, "body_too_large", 413},
	} {
		t.Run(c.name, func(t *testing.T) {
			rr := speedtestRequest(context.Background(), s, "POST", "", c.body, "", c.origin, c.auth)
			if rr.Code != c.code || c.key != "" && !strings.Contains(rr.Body.String(), `"error":"`+c.key+`"`) {
				t.Fatalf("expected %d / %s; got %d %s", c.code, c.key, rr.Code, rr.Body)
			}
		})
	}
	if probes.Load() != 0 {
		t.Fatal("invalid request started a probe")
	}
}

func TestApplySelectedSpeedtestResult(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	cfg := config.Default()
	cfg.DNSEnabled = false
	cfg.HTTPEnabled = false
	cfg.HostFile = ""
	cfg.Web.Password = testPassword
	cfg.AkamaiCDNIP = "192.0.2.7"
	cfg.ServiceIPs["XboxApp"] = "192.0.2.8"
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	a, err := app.New(path, cfg, slog.New(slog.DiscardHandler), "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	parent, stop := context.WithCancel(context.Background())
	defer stop()
	load := func(profile speedtest.Profile, filters speedtest.CandidateFilters) ([]ipdata.Entry, error) {
		entries, err := candidateFixture(profile, filters)
		return append(entries, ipdata.Entry{IP: net.ParseIP("192.0.2.42")}), err
	}
	jobs := newSpeedtestJobs(parent, load, func(_ context.Context, _ speedtestRun, emit func(speedtest.ProbeEvent)) {
		results := []speedtest.Result{
			{IP: net.ParseIP("192.0.2.40"), SpeedMiBPS: 12, Bytes: 2 << 20, RTT: 5 * time.Millisecond, TTL: 52},
			{IP: net.ParseIP("192.0.2.41"), SpeedMiBPS: 8, Bytes: 2 << 20},
			{IP: net.ParseIP("192.0.2.42"), Err: errors.New("private probe diagnostics"), Bytes: 1},
		}
		for _, i := range []int{1, 0, 2} {
			emit(speedtest.ProbeEvent{Index: i})
			emit(speedtest.ProbeEvent{Index: i, Result: &results[i]})
		}
	})
	s := New(a, testAuthority, testPassword, false)
	s.registerSpeedtests(jobs)
	speedtestReply(t, callSpeedtest(s, "POST", "", `{"service":"XboxGlobal","expected_count":3}`, ""), 202)
	job := waitSpeedtest(t, s, "completed")
	if len(job.Results) != 3 || job.Results[0].ID != 2 || job.Results[0].RTTMS != nil || job.Results[0].TTL != nil || job.Results[2].Error == nil || *job.Results[2].Error != "download_failed" {
		t.Fatalf("unexpected result table %+v", job.Results)
	}
	_, rev, err := a.ReadMappingConfig()
	if err != nil {
		t.Fatal(err)
	}
	tag := `"` + rev + `"`
	applyPath := "/" + job.ID + "/apply"
	before := readTestConfig(t, path)
	snap := a.Snapshot()
	for _, c := range []struct {
		path, body, etag string
		code             int
	}{
		{applyPath, `{"result_id":3}`, tag, 422},
		{applyPath, `{"result_id":9}`, tag, 422},
		{applyPath, `{"result_id":2,"service":"XboxApp"}`, tag, 400},
		{applyPath, `{"result_id":2}`, "", 428},
		{"/obsolete/apply", `{"result_id":2}`, tag, 404},
	} {
		if w := callSpeedtest(s, "POST", c.path, c.body, c.etag); w.Code != c.code {
			t.Fatalf("apply %s: %d %s, want %d", c.path, w.Code, w.Body, c.code)
		}
		if !bytes.Equal(before, readTestConfig(t, path)) || a.Snapshot() != snap {
			t.Fatal("failed apply modified config")
		}
	}
	done := callSpeedtest(s, "POST", applyPath, `{"result_id":2}`, tag)
	if done.Code != 204 || done.Header().Get("ETag") == tag || done.Header().Get("ETag") == "" {
		t.Fatalf("apply status %d, ETag %s, %s", done.Code, done.Header().Get("ETag"), done.Body)
	}
	updated, revision, err := a.ReadMappingConfig()
	if err != nil {
		t.Fatal(err)
	}
	if updated.ServiceIPs["XboxGlobal"] != "192.0.2.41" || updated.ServiceIPs["XboxApp"] != "192.0.2.8" || updated.AkamaiCDNIP != "192.0.2.7" {
		t.Fatalf("unexpected applied mappings %+v", updated)
	}
	ips, _ := a.Snapshot().Resolve("assets1.xboxlive.com", "A")
	if len(ips) != 1 || ips[0].String() != "192.0.2.41" {
		t.Fatalf("running snapshot: %v", ips)
	}
	updated.ServiceIPs["XboxCn2"] = "192.0.2.99"
	if _, err := a.UpdateMappingConfig(updated, revision); err != nil {
		t.Fatal(err)
	}
	before = readTestConfig(t, path)
	snap = a.Snapshot()
	stale := callSpeedtest(s, "POST", applyPath, `{"result_id":1}`, done.Header().Get("ETag"))
	if stale.Code != 409 || !bytes.Equal(before, readTestConfig(t, path)) || a.Snapshot() != snap {
		t.Fatalf("stale apply altered config: %d %s", stale.Code, stale.Body)
	}
}

func TestSpeedtestReplacementWaitsForApply(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	cfg := config.Default()
	cfg.DNSEnabled, cfg.HTTPEnabled = false, false
	cfg.HostFile = filepath.Join(dir, "Host.json")
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	a, err := app.New(path, cfg, slog.New(slog.DiscardHandler), "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(cfg.HostFile, 0o600); err != nil {
		t.Fatal(err)
	}
	var starts atomic.Int32
	replacementReady := make(chan struct{})
	load := func(profile speedtest.Profile, filters speedtest.CandidateFilters) ([]ipdata.Entry, error) {
		if starts.Add(1) == 2 {
			close(replacementReady)
		}
		return candidateFixture(profile, filters)
	}
	jobs := newSpeedtestJobs(context.Background(), load, func(_ context.Context, run speedtestRun, emit func(speedtest.ProbeEvent)) {
		for i, entry := range run.Entries {
			emit(speedtest.ProbeEvent{Index: i})
			result := speedtest.Result{IP: entry.IP, Bytes: 4096, SpeedMiBPS: 1}
			emit(speedtest.ProbeEvent{Index: i, Result: &result})
		}
	})
	s := New(a, testAuthority, testPassword, false)
	s.registerSpeedtests(jobs)
	speedtestReply(t, callSpeedtest(s, "POST", "", startGlobal, ""), 202)
	old := waitSpeedtest(t, s, "completed")
	_, rev, err := a.ReadMappingConfig()
	if err != nil {
		t.Fatal(err)
	}
	applied := make(chan *httptest.ResponseRecorder, 1)
	go func() { applied <- callSpeedtest(s, "POST", "/"+old.ID+"/apply", `{"result_id":1}`, `"`+rev+`"`) }()

	var writer *os.File
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		fd, err := syscall.Open(cfg.HostFile, syscall.O_WRONLY|syscall.O_NONBLOCK, 0)
		if err == nil {
			writer = os.NewFile(uintptr(fd), cfg.HostFile)
			break
		}
		if !errors.Is(err, syscall.ENXIO) {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if writer == nil {
		t.Fatal("apply did not reach snapshot preflight")
	}
	defer writer.Close()
	defer func() { _, _ = writer.WriteString("[]") }()

	next := make(chan *httptest.ResponseRecorder, 1)
	go func() { next <- callSpeedtest(s, "POST", "", startGlobal, "") }()
	select {
	case <-replacementReady:
	case <-time.After(time.Second):
		t.Fatal("replacement did not prepare candidates")
	}
	select {
	case response := <-next:
		t.Fatalf("replacement published during apply: %d %s", response.Code, response.Body)
	case <-time.After(60 * time.Millisecond):
	}
	polled := make(chan *httptest.ResponseRecorder, 1)
	go func() { polled <- callSpeedtest(s, "GET", "/current", "", "") }()
	select {
	case response := <-polled:
		if got := speedtestReply(t, response, 200); got.ID != old.ID {
			t.Fatalf("replacement visible before apply finished: %s", got.ID)
		}
	case <-time.After(time.Second):
		t.Fatal("apply blocked job polling")
	}
	if _, err := writer.WriteString("[]"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case response := <-applied:
		if response.Code != 204 {
			t.Fatalf("apply failed: %d %s", response.Code, response.Body)
		}
	case <-time.After(time.Second):
		t.Fatal("apply did not finish")
	}
	select {
	case response := <-next:
		if got := speedtestReply(t, response, 202); got.ID == old.ID {
			t.Fatal("replacement did not publish")
		}
	case <-time.After(time.Second):
		t.Fatal("replacement did not start after apply")
	}
}

func readTestConfig(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
