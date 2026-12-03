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
	conc := r.Concurrency
	if conc <= 0 {
		conc = 16
	}
	rangeMB := r.RangeMB
	if rangeMB <= 0 {
		rangeMB = 10
	}
	results := make([]Result, len(r.Entries))
	sem := make(chan struct{}, conc)
	var wg sync.WaitGroup
	for i, e := range r.Entries {
		wg.Add(1)
		go func(i int, e ipdata.Entry) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i] = r.measureOne(ctx, e, rangeMB)
		}(i, e)
	}
	wg.Wait()
	// sort by speed desc, successful first
	sortResults(results)
	return results
}

// measureOne pings and downloads in parallel for one entry.
func (r *Runner) measureOne(ctx context.Context, e ipdata.Entry, rangeMB int) Result {
	res := Result{IP: e.IP, Location: e.Location}
	done := make(chan PingResult, 1)
	go func() { done <- Ping(e.IP, r.Timeout) }()

	urlPort := urlPortOf(r.URL)
	transport := PinnedTransport(e.IP, urlPort, r.Timeout)
	client := &http.Client{Transport: transport, Timeout: r.Timeout}

	start := time.Now()
	var body int64
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.URL, nil)
	if err == nil {
		req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", int64(rangeMB)*1024*1024-1))
		var resp *http.Response
		resp, err = client.Do(req)
		if err == nil {
			if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent {
				buf := make([]byte, 64*1024)
				for {
					var n int
					n, err = resp.Body.Read(buf)
					body += int64(n)
					if err != nil {
						if err == io.EOF {
							err = nil
						}
						break
					}
					if ctx.Err() != nil {
						break
					}
				}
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
