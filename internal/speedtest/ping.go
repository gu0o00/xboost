package speedtest

import (
	"context"
	"fmt"
	"net"
	"os"
	"syscall"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
)

// PingResult carries one ICMP probe outcome.
type PingResult struct {
	TTL int
	RTT time.Duration
	Err error
}

// Ping sends one ICMP echo to ip and waits up to timeout.
func Ping(ip net.IP, timeout time.Duration) PingResult {
	return pingContext(context.Background(), ip, timeout)
}

func pingContext(ctx context.Context, ip net.IP, timeout time.Duration) PingResult {
	if err := ctx.Err(); err != nil {
		return PingResult{Err: err}
	}
	if ip.To4() == nil {
		return PingResult{Err: fmt.Errorf("icmp ping supports IPv4 only in v1")}
	}
	conn, err := icmp.ListenPacket("ip4:icmp", "0.0.0.0")
	if err != nil {
		return PingResult{Err: fmt.Errorf("icmp listen: %w", err)}
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	msg := &icmp.Message{
		Type: ipv4.ICMPTypeEcho, Code: 0,
		Body: &icmp.Echo{ID: os.Getpid() & 0xffff, Seq: 1},
	}
	b, err := msg.Marshal(nil)
	if err != nil {
		return PingResult{Err: err}
	}
	dst := &net.IPAddr{IP: ip}
	start := time.Now()
	if _, err := conn.WriteTo(b, dst); err != nil {
		return PingResult{Err: err}
	}
	_ = conn.SetDeadline(time.Now().Add(timeout))
	for {
		rb := make([]byte, 1500)
		n, from, err := conn.ReadFrom(rb)
		if err != nil {
			return PingResult{Err: err}
		}
		rm, err := icmp.ParseMessage(1 /*ip4:icmp*/, rb[:n])
		if err != nil {
			continue
		}
		if rm.Type != ipv4.ICMPTypeEchoReply {
			continue
		}
		if fromAddr, ok := from.(*net.IPAddr); !ok || !fromAddr.IP.Equal(ip) {
			continue
		}
		rtt := time.Since(start)
		ttl := ttlFromIPHeader(rb[:n])
		return PingResult{TTL: ttl, RTT: rtt}
	}
}

// ttlFromIPHeader extracts the TTL field of the raw IPv4 header when present.
func ttlFromIPHeader(b []byte) int {
	if len(b) >= 9 {
		return int(b[8])
	}
	return 0
}

var _ = syscall.Socket // keep import if platform code grows
