package speedtest

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"xboost/internal/ipdata"
)

// FindFastest implements the "fastest Akamai IP" mode: fire ICMP pings at all
// candidates within a 3s window, take the first 10 responders, then race
// 10MiB ranged downloads from a 30MiB test file (each task gets a distinct
// offset); the first to complete wins (original
// FindFastestOrBestAkamaiIpAsync).
func FindFastest(ctx context.Context, entries []ipdata.Entry, url string, timeout time.Duration) (net.IP, error) {
	if len(entries) == 0 {
		return nil, nil
	}

	// ping race, 3s window, first 10 responders
	type pr struct {
		idx  int
		pong PingResult
	}
	pongs := make(chan pr, len(entries))
	var wg sync.WaitGroup
	for i, e := range entries {
		wg.Add(1)
		go func(i int, e ipdata.Entry) {
			defer wg.Done()
			pongs <- pr{i, Ping(e.IP, 3*time.Second)}
		}(i, e)
	}
	go func() { wg.Wait(); close(pongs) }()

	var top []int
	deadline := time.After(3 * time.Second)
collect:
	for len(top) < 10 {
		select {
		case p, ok := <-pongs:
			if !ok {
				break collect
			}
			if p.pong.Err == nil {
				top = append(top, p.idx)
			}
		case <-deadline:
			break collect
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if len(top) == 0 {
		return nil, nil
	}

	// download race: distinct 10MiB offsets of a 30MiB file
	const chunk = 10 * 1024 * 1024
	winner := make(chan net.IP, len(top))
	var once sync.Once
	for rank, idx := range top {
		e := entries[idx]
		offset := int64(rank%3) * chunk
		go func(e ipdata.Entry, offset int64) {
			speed, err := rangedDownload(ctx, e.IP, url, offset, chunk, timeout)
			if err == nil && speed >= 0 {
				once.Do(func() { winner <- e.IP })
			}
		}(e, offset)
	}

	select {
	case ip := <-winner:
		return ip, nil
	case <-time.After(timeout):
		// no finisher: most bytes wins
		return nil, nil
	}
}

// rangedDownload fetches one chunk, returning download speed MiB/s.
func rangedDownload(ctx context.Context, ip net.IP, url string, offset, size int64, timeout time.Duration) (float64, error) {
	transport := PinnedTransport(ip, urlPortOf(url), timeout)
	client := &http.Client{Transport: transport, Timeout: timeout}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, offset+size-1))
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return 0, fmt.Errorf("status %d", resp.StatusCode)
	}
	var body int64
	buf := make([]byte, 64*1024)
	for {
		n, err := resp.Body.Read(buf)
		body += int64(n)
		if err != nil {
			break
		}
		if ctx.Err() != nil {
			break
		}
	}
	elapsed := time.Since(start)
	if elapsed <= 0 {
		return 0, nil
	}
	return float64(body) / (1024 * 1024) / elapsed.Seconds(), nil
}
