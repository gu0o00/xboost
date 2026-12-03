package dnssrv

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/miekg/dns"
)

// dohQuery resolves name via DoH (JSON API style, like the original
// DnsHelper.GetConfigureDoH) and replies to peer. Returns false on failure so
// the caller falls through to the raw relay.
func (s *Server) dohQuery(name string, qtype uint16, req *dns.Msg, peer *net.UDPAddr) bool {
	if s.DoHURL == "" {
		return false
	}
	ips, err := dohResolve(s.DoHURL, name, qtype, 3*time.Second)
	if err != nil {
		return false
	}
	s.debug(peer, "dns doh", name, "ips", joinIPs(ips))
	s.answer(req, peer, qtypeName(qtype), ips)
	s.Stats.QueriesAnswered.Add(1)
	return true
}

// dohResolve performs a DNS-over-HTTPS JSON lookup
// (GET ?name=&type= with Accept: application/dns-json).
func dohResolve(url, name string, qtype uint16, timeout time.Duration) ([]net.IP, error) {
	type dohAnswer struct {
		Name string `json:"name"`
		Type uint16 `json:"type"`
		TTL  int    `json:"TTL"`
		Data string `json:"data"`
	}
	type dohResp struct {
		Status int         `json:"Status"`
		Answer []dohAnswer `json:"Answer"`
	}

	client := &http.Client{Timeout: timeout}
	url = url + "?name=" + name + "&type=" + strconv.Itoa(int(qtype))
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/dns-json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("doh status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var dr dohResp
	if err := json.Unmarshal(body, &dr); err != nil {
		return nil, err
	}
	var ips []net.IP
	for _, a := range dr.Answer {
		if a.Type != qtype {
			continue
		}
		if ip := net.ParseIP(a.Data); ip != nil {
			ips = append(ips, ip)
		}
	}
	return ips, nil
}

func qtypeName(qtype uint16) string {
	if qtype == dns.TypeAAAA {
		return "AAAA"
	}
	return "A"
}
