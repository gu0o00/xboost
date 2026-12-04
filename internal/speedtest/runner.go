// Package speedtest implements the CDN IP speed test: ICMP ping plus ranged
// HTTP download against a pinned IP with the real Host header, ported from
// SpeedTestService.cs.
package speedtest

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"xboost/internal/ipdata"
)

// TestFile is a CDN test URL for one list name.
type TestFile struct {
	ID      string
	List    string // "XboxCn1" etc.; "*" matches any
	URL     string
	RangeMB int // ranged-download size in MiB, default 10
}

// Result is one measured candidate.
type Result struct {
	IP         net.IP
	Location   string
	TTL        int
	RTT        time.Duration
	SpeedMiBPS float64
	Bytes      int64
	Err        error
}

// Runner measures a list of entries against a test URL.
type Runner struct {
	Entries     []ipdata.Entry
	URL         string
	Concurrency int
	Timeout     time.Duration
	RangeMB     int
}

// Run measures all entries concurrently and returns results sorted by speed
// descending (entries with errors keep partial bytes).
func (r *Runner) Run(ctx context.Context) []Result {
	return r.run(ctx, 0, nil)
}

func (r *Runner) RunLimited(ctx context.Context, maxBytes int64) []Result {
	return r.run(ctx, maxBytes, nil)
}

// ProbeEvent uses the candidate index, independent of completion order. A nil Result marks the start.
type ProbeEvent struct {
	Index  int
	Result *Result
}

func (r *Runner) RunLimitedProgress(ctx context.Context, maxBytes int64, emit func(ProbeEvent)) {
	r.run(ctx, maxBytes, emit)
}

func (r *Runner) run(ctx context.Context, maxBytes int64, emit func(ProbeEvent)) []Result {
	conc := r.Concurrency
	if conc <= 0 {
		conc = 16
	}
	rangeMB := r.RangeMB
	if rangeMB <= 0 {
		rangeMB = 10
	}
	var results []Result
	if emit == nil {
		results = make([]Result, len(r.Entries))
	}
	sem := make(chan struct{}, conc)
	var wg sync.WaitGroup
	started := 0
schedule:
	for i, e := range r.Entries {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break schedule
		}
		if ctx.Err() != nil {
			<-sem
			break
		}
		started++
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			if emit == nil {
				results[i] = r.measureOne(ctx, e, rangeMB, maxBytes)
				return
			}
			probeCtx, cancel := context.WithTimeout(ctx, r.Timeout)
			defer cancel()
			emit(ProbeEvent{Index: i})
			result := r.measureOne(probeCtx, e, rangeMB, maxBytes)
			emit(ProbeEvent{Index: i, Result: &result})
		}()
	}
	wg.Wait()
	if emit != nil {
		return nil
	}
	results = results[:started]
	sortResults(results)
	return results
}

// measureOne pings and downloads in parallel for one entry.
func (r *Runner) measureOne(ctx context.Context, e ipdata.Entry, rangeMB int, maxBytes int64) Result {
	res := Result{IP: e.IP, Location: e.Location}
	if ctx.Err() != nil {
		res.Err = ctx.Err()
		return res
	}
	done := make(chan PingResult, 1)
	go func() { done <- pingContext(ctx, e.IP, r.Timeout) }()

	urlPort := urlPortOf(r.URL)
	transport := PinnedTransport(e.IP, urlPort, r.Timeout)
	client := &http.Client{Transport: transport, Timeout: r.Timeout}
	rangeBytes := int64(rangeMB) * 1024 * 1024
	if maxBytes > 0 {
		finishDial := bindProbeDial(ctx, transport)
		defer finishDial()
		rangeBytes = min(rangeBytes, maxBytes)
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}

	start := time.Now()
	var body int64
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.URL, nil)
	if err == nil {
		req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", rangeBytes-1))
		var resp *http.Response
		resp, err = client.Do(req)
		if err == nil {
			if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent {
				body, err = readProbeBody(ctx, resp.Body, maxBytes)
				_ = resp.Body.Close()
			} else {
				err = fmt.Errorf("status %d", resp.StatusCode)
				_ = resp.Body.Close()
			}
		}
	}
	elapsed := time.Since(start)
	if elapsed > 0 {
		res.SpeedMiBPS = float64(body) / (1024 * 1024) / elapsed.Seconds()
	}
	res.Bytes = body
	res.Err = err

	if pr := <-done; pr.Err == nil {
		res.TTL = pr.TTL
		res.RTT = pr.RTT
	}
	return res
}

func readProbeBody(ctx context.Context, reader io.Reader, maxBytes int64) (int64, error) {
	if maxBytes > 0 {
		reader = io.LimitReader(reader, maxBytes)
	}
	var body int64
	buf := make([]byte, 64*1024)
	for {
		n, err := reader.Read(buf)
		body += int64(n)
		if err == io.EOF || maxBytes > 0 && body == maxBytes {
			if maxBytes > 0 && body == 0 {
				return 0, io.ErrUnexpectedEOF
			}
			return body, nil
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			if maxBytes > 0 {
				return body, ctxErr
			}
			return body, err
		}
		if err != nil {
			return body, err
		}
	}
}

func sortResults(rs []Result) {
	for i := 1; i < len(rs); i++ {
		for j := i; j > 0; j-- {
			if better(rs[j], rs[j-1]) {
				rs[j], rs[j-1] = rs[j-1], rs[j]
			} else {
				break
			}
		}
	}
}

func better(a, b Result) bool {
	if (a.Err == nil) != (b.Err == nil) {
		return a.Err == nil
	}
	return a.SpeedMiBPS > b.SpeedMiBPS
}

// urlPortOf extracts the port of a test URL (default 80).
func urlPortOf(raw string) int {
	u, err := url.Parse(raw)
	if err != nil {
		return 80
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err == nil {
			return n
		}
	}
	return 80
}
