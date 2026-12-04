package speedtest

import (
	"context"
	"net"
	"net/http"
	"sync"
	"time"
)

// PinnedTransport returns an http.Transport whose DialContext connects to
// the pinned ip instead of resolving the URL host (the original's
// MeasureHttpLatencyAsync ConnectCallback trick).
func PinnedTransport(ip net.IP, port int, timeout time.Duration) *http.Transport {
	return &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			d := net.Dialer{Timeout: timeout}
			return d.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), itoa(port)))
		},
		DisableKeepAlives:     true,
		DisableCompression:    true,
		MaxIdleConns:          1,
		ResponseHeaderTimeout: timeout,
	}
}

func bindProbeDial(ctx context.Context, transport *http.Transport) func() {
	ctx, cancel := context.WithCancel(ctx)
	dial := transport.DialContext
	var mu sync.Mutex
	var pending sync.WaitGroup
	// net/http detaches pending dials from request cancellation.
	transport.DialContext = func(_ context.Context, network, addr string) (net.Conn, error) {
		mu.Lock()
		if err := ctx.Err(); err != nil {
			mu.Unlock()
			return nil, err
		}
		pending.Add(1)
		mu.Unlock()
		defer pending.Done()
		conn, err := dial(ctx, network, addr)
		if err == nil && ctx.Err() != nil {
			_ = conn.Close()
			return nil, ctx.Err()
		}
		return conn, err
	}
	return func() {
		mu.Lock()
		cancel()
		mu.Unlock()
		pending.Wait()
		transport.CloseIdleConnections()
	}
}

func itoa(i int) string {
	if i == 0 {
		return "80"
	}
	return strconvItoa(i)
}
