package dnssrv

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/miekg/dns"
)

// Stats aggregates hit counters for status reporting.
type Stats struct {
	QueriesAnswered atomic.Int64
	Relayed         atomic.Int64
	SRVBlocked      atomic.Int64
	AAAAFiltered    atomic.Int64
	Malformed       atomic.Int64
}

// SnapshotProvider supplies the current mapping snapshot.
type SnapshotProvider interface {
	Snapshot() *Snapshot
}

// Server is the intercepting UDP DNS server.
type Server struct {
	Provider SnapshotProvider
	Upstream *net.UDPAddr // raw relay target
	DoHURL   string       // empty disables DoH
	Log      *slog.Logger
	Stats    Stats

	conn     *net.UDPConn
	sem      chan struct{} // bound concurrency
	lastMal  atomic.Int64  // last malformed log unixnano
	shutdown atomic.Bool
}

// New creates the server bound to ip:port ("" listens on all addresses).
func New(listenIP string, port int) (*Server, error) {
	addr := net.JoinHostPort(listenIP, strconv.Itoa(port))
	if listenIP == "" {
		addr = ":" + strconv.Itoa(port)
	}
	udpAddr, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", addr, err)
	}
	conn, err := net.ListenUDP("udp", udpAddr)
	if err != nil {
		return nil, fmt.Errorf("listen udp %s: %w", addr, err)
	}
	return &Server{conn: conn, sem: make(chan struct{}, 256)}, nil
}

// ListenAndServe serves until ctx is cancelled.
func (s *Server) ListenAndServe(ctx context.Context) error {
	buf := make([]byte, 4096)
	go func() {
		<-ctx.Done()
		s.shutdown.Store(true)
		s.conn.Close()
	}()
	for {
		n, peer, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			if s.shutdown.Load() {
				return nil
			}
			return fmt.Errorf("dns read: %w", err)
		}
		packet := make([]byte, n)
		copy(packet, buf[:n])
		s.sem <- struct{}{}
		go func(packet []byte, peer *net.UDPAddr) {
			defer func() { <-s.sem }()
			s.handle(packet, peer)
		}(packet, peer)
	}
}

// handle runs the query pipeline for one datagram.
func (s *Server) handle(packet []byte, peer *net.UDPAddr) {
	msg := new(dns.Msg)
	if err := msg.Unpack(packet); err != nil || len(msg.Question) != 1 {
		s.throttledMalformed(peer)
		s.relayRaw(packet, peer)
		return
	}
	q := msg.Question[0]
	if q.Qclass != dns.ClassINET {
		s.relayRaw(packet, peer)
		return
	}

	snap := s.Provider.Snapshot()
	name := strings.TrimSuffix(q.Name, ".")

	switch q.Qtype {
	case dns.TypeA:
		if ips, ok := snap.Resolve(name, "A"); ok {
			s.debug(peer, "dns A", name, "ips", joinIPs(ips))
			s.answer(msg, peer, "A", ips)
			s.Stats.QueriesAnswered.Add(1)
			return
		}
		if s.dohQuery(name, dns.TypeA, msg, peer) {
			return
		}
	case dns.TypeAAAA:
		if snap.AAAABlocked {
			s.debug(peer, "dns AAAA blocked", name)
			s.answerEmpty(msg, peer)
			s.Stats.AAAAFiltered.Add(1)
			return
		}
		if ips, ok := snap.Resolve(name, "AAAA"); ok {
			s.debug(peer, "dns AAAA", name, "ips", joinIPs(ips))
			s.answer(msg, peer, "AAAA", ips)
			s.Stats.QueriesAnswered.Add(1)
			return
		}
		if s.dohQuery(name, dns.TypeAAAA, msg, peer) {
			return
		}
	case dns.TypeSRV:
		if _, blocked := snap.SRVBlocked[lowerName(name)]; blocked {
			s.debug(peer, "dns SRV blocked", name)
			s.answerEmpty(msg, peer)
			s.Stats.SRVBlocked.Add(1)
			return
		}
	}
	s.debug(peer, "dns relay", name)
	s.relayRaw(packet, peer)
}

// answer sends a synthesized reply with the given A/AAAA records.
func (s *Server) answer(req *dns.Msg, peer *net.UDPAddr, rrtype string, ips []net.IP) {
	reply := new(dns.Msg)
	reply.SetReply(req)
	q := req.Question[0]
	if rrtype == "A" {
		for _, ip := range ips {
			rr := new(dns.A)
			rr.Hdr = dns.RR_Header{Name: q.Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 100}
			rr.A = ip
			reply.Answer = append(reply.Answer, rr)
		}
	} else {
		for _, ip := range ips {
			rr := new(dns.AAAA)
			rr.Hdr = dns.RR_Header{Name: q.Name, Rrtype: dns.TypeAAAA, Class: dns.ClassINET, Ttl: 100}
			rr.AAAA = ip
			reply.Answer = append(reply.Answer, rr)
		}
	}
	s.send(reply, peer)
}

// answerEmpty sends a NOERROR reply with zero answers.
func (s *Server) answerEmpty(req *dns.Msg, peer *net.UDPAddr) {
	reply := new(dns.Msg)
	reply.SetReply(req)
	s.send(reply, peer)
}

// send marshals and sends, setting TC when the message exceeds the UDP
// buffer size.
func (s *Server) send(msg *dns.Msg, peer *net.UDPAddr) {
	data, err := msg.Pack()
	if err != nil {
		return
	}
	if len(data) > 512 {
		msg.Truncated = true
		data, _ = msg.Pack()
	}
	_, _ = s.conn.WriteToUDP(data, peer)
}

// relayRaw forwards the original wire bytes to the upstream resolver and
// relays the response (3s timeout), mirroring the original.
func (s *Server) relayRaw(packet []byte, peer *net.UDPAddr) {
	if s.Upstream == nil {
		return
	}
	c, err := net.DialUDP("udp", nil, s.Upstream)
	if err != nil {
		return
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := c.Write(packet); err != nil {
		return
	}
	buf := make([]byte, 4096)
	n, err := c.Read(buf)
	if err != nil {
		return
	}
	_, _ = s.conn.WriteToUDP(buf[:n], peer)
	s.Stats.Relayed.Add(1)
}

// debug logs a query event at debug level (no-op when Log is nil or level
// above debug).
func (s *Server) debug(peer *net.UDPAddr, event, name string, kv ...string) {
	if s.Log == nil {
		return
	}
	attrs := []any{"event", event, "name", name, "peer", peer.String()}
	for i := 0; i+1 < len(kv); i += 2 {
		attrs = append(attrs, kv[i], kv[i+1])
	}
	s.Log.Debug("query", attrs...)
}

// joinIPs renders IPs compactly for logs.
func joinIPs(ips []net.IP) string {
	parts := make([]string, len(ips))
	for i, ip := range ips {
		parts[i] = ip.String()
	}
	return strings.Join(parts, ",")
}

// throttledMalformed logs malformed packets at most once per second.
func (s *Server) throttledMalformed(peer *net.UDPAddr) {
	s.Stats.Malformed.Add(1)
	if s.Log == nil {
		return
	}
	now := time.Now().UnixNano()
	last := s.lastMal.Load()
	if now-last < int64(time.Second) {
		return
	}
	if s.lastMal.CompareAndSwap(last, now) {
		s.Log.Warn("malformed dns packet", "peer", peer.String())
	}
}
