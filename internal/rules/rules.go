// Package rules holds the ported domain rule tables from the original
// XboxDownload DnsMappingGenerator.HostRules. v1 includes the Xbox console
// groups plus XboxApp; the table shape allows adding more groups later.
package rules

// ServiceRule is one service group: hosts map to the chosen IP, redirects
// map to the local machine (so traffic reaches the 302 server), and
// blacklist domains are answered empty / 0.0.0.0 in exports.
type ServiceRule struct {
	Key         string
	Description string
	Hosts       []string
	Redirects   []string
	Blacklist   []string
}

// Services is the v1 rule table, ported verbatim from
// XboxDownload/Services/DnsMappingGenerator.cs HostRules.
var Services = []ServiceRule{
	{
		Key:         "XboxGlobal",
		Description: "Xbox Global",
		Hosts: []string{
			"assets1.xboxlive.com", "assets2.xboxlive.com",
			"xvcf1.xboxlive.com", "xvcf2.xboxlive.com",
			"d1.xboxlive.com", "d2.xboxlive.com",
			"dlassets.xboxlive.com", "dlassets2.xboxlive.com",
		},
		Redirects: []string{
			"5.xb.delivery.microsoft.com",
			"assets1.xboxlive.com.edgesuite.net",
			"cl-glcb907925.gcdn.co",
			"fg.microsoft.map.fastly.net",
		},
	},
	{
		Key:         "XboxCn1",
		Description: "Xbox CN1",
		Hosts: []string{
			"assets1.xboxlive.cn", "assets2.xboxlive.cn",
			"d1.xboxlive.cn", "d2.xboxlive.cn",
		},
	},
	{
		Key:         "XboxCn2",
		Description: "Xbox CN2",
		Hosts: []string{
			"dlassets.xboxlive.cn", "dlassets2.xboxlive.cn",
		},
	},
	{
		Key:         "XboxApp",
		Description: "MS Store App",
		Hosts: []string{
			"dl.delivery.mp.microsoft.com", "tlu.dl.delivery.mp.microsoft.com", "1d.tlu.dl.delivery.mp.microsoft.com",
		},
	},
}

// SRVBlocked are the SRV query names answered with an empty NOERROR reply so
// the console cannot discover and prefer its own CDN servers.
// Ported from DnsConnectionListener.cs lines 760-766.
var SRVBlocked = []string{
	"assets-srvs.xboxlive.com",
	"assets-srvs-net.trafficmanager.net",
	"assets-srvs-apac.delivery.microsoft.com",
	"assets-srvs-na.delivery.microsoft.net",
}

// AkamaiKeys expands the "Akamai" alias to the service keys that ride on
// Akamai anycast (original ResolveKeys("Akamai*") minus the non-v1 groups).
func AkamaiKeys() []string {
	return []string{"XboxGlobal", "XboxApp"}
}

// Keys returns all service keys in table order.
func Keys() []string {
	keys := make([]string, len(Services))
	for i, s := range Services {
		keys[i] = s.Key
	}
	return keys
}

// ByKey returns the rule for a key, or nil.
func ByKey(key string) *ServiceRule {
	for i := range Services {
		if Services[i].Key == key {
			return &Services[i]
		}
	}
	return nil
}

// ResolveKeys expands "Akamai" to the alias group; otherwise it returns the
// key itself (mirroring the original ResolveKeys).
func ResolveKeys(key string) []string {
	if key == "Akamai" {
		return AkamaiKeys()
	}
	return []string{key}
}

// Lookup maps a hostname to its service key (Hosts + Redirects + Blacklist),
// case-insensitive; ok is false when unknown.
func Lookup(host string) (key string, ok bool) {
	lc := lower(host)
	for i := range Services {
		s := &Services[i]
		for _, h := range s.Hosts {
			if lower(h) == lc {
				return s.Key, true
			}
		}
		for _, h := range s.Redirects {
			if lower(h) == lc {
				return s.Key, true
			}
		}
		for _, h := range s.Blacklist {
			if lower(h) == lc {
				return s.Key, true
			}
		}
	}
	return "", false
}

func lower(s string) string {
	b := []byte(s)
	for i := range b {
		if b[i] >= 'A' && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}

// ExportFormat selects the GenerateDnsMapping output format.
type ExportFormat int

const (
	FormatHosts ExportFormat = iota
	FormatDnsmasq
)

// Export reproduces the original DnsMappingGenerator.GenerateDnsMapping
// (export mode): "# Description" header, hosts mapped to ip, blacklist
// entries to 0.0.0.0, in dnsmasq or hosts format.
func Export(key, ip string, format ExportFormat) string {
	keys := ResolveKeys(key)
	var out []byte
	for i, k := range keys {
		s := ByKey(k)
		if s == nil {
			out = append(out, ("# Unknown host key: " + k + "\n")...)
			continue
		}
		out = append(out, ("# " + s.Description + "\n")...)
		for _, host := range s.Hosts {
			out = append(out, line(host, ip, format)...)
		}
		for _, host := range s.Blacklist {
			out = append(out, line(host, "0.0.0.0", format)...)
		}
		if i < len(keys)-1 {
			out = append(out, '\n')
		}
	}
	return string(out)
}

func line(host, ip string, format ExportFormat) []byte {
	if format == FormatDnsmasq {
		return []byte("address=/" + host + "/" + ip + "\n")
	}
	return []byte(ip + " " + host + "\n")
}
