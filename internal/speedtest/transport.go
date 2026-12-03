package speedtest

import (
	"context"
	"net"
	"net/http"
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

func itoa(i int) string {
	if i == 0 {
		return "80"
	}
	return strconvItoa(i)
}
