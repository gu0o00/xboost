// Package ipdata parses and serves the IP.*.txt candidate lists copied from
// the original XboxDownload repo, with region filtering.
package ipdata

import (
	"bufio"
	"bytes"
	"embed"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

//go:embed data/*.txt
var embedded embed.FS

// Entry is one candidate IP with its location annotation.
type Entry struct {
	IP       net.IP
	Location string
}

// List is a named set of entries (e.g. "XboxCn1").
type List struct {
	Name    string
	Entries []Entry
}

// RegionFilter matches the parenthesized location text, ported from
// SpeedTestDataBuilder.BuildLocationFilters.
type RegionFilter struct {
	Key      string
	Keywords []string
}

var RegionFilters = []RegionFilter{
	{"telecom", []string{"电信", "電信", "Telecom"}},
	{"unicom", []string{"联通", "聯通", "Unicom"}},
	{"mobile", []string{"移动", "移動", "Mobile"}},
	{"hk", []string{"香港", "HK,", "Hong Kong"}},
	{"tw", []string{"台湾", "台灣", "TW,", "Taiwan"}},
	{"jp", []string{"日本", "JP,", "Japan"}},
	{"kr", []string{"韩国", "韓國", "KR,", "South Korea"}},
	{"sg", []string{"新加坡", "SG,", "Singapore"}},
}

// lineRe matches "IP\t(location)" / "IP  (location)" lines.
var lineRe = regexp.MustCompile(`^(\S+)\s+[(（](.*)[)）]\s*$`)

// Parse parses IP-list content (first line is the list name header).
func Parse(name string, data []byte) (*List, error) {
	list := &List{Name: name}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 64*1024)
	first := true
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if first { // header line like "XboxCn1"
			first = false
			if !strings.Contains(line, "\t") && !strings.ContainsAny(line, "(") {
				continue
			}
		}
		m := lineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		ip := net.ParseIP(m[1])
		if ip == nil {
			continue
		}
		list.Entries = append(list.Entries, Entry{IP: ip, Location: strings.TrimSpace(m[2])})
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("scan %s: %w", name, err)
	}
	return list, nil
}

// Load returns the named list, preferring a downloaded file in dataDir over
// the embedded copy. name is without the "IP." prefix and ".txt" suffix,
// e.g. "XboxCn1".
func Load(dataDir, name string) (*List, error) {
	if dataDir != "" {
		path := filepath.Join(dataDir, "IP", "IP."+name+".txt")
		if data, err := os.ReadFile(path); err == nil {
			return Parse(name, data)
		}
	}
	data, err := embedded.ReadFile("data/IP." + name + ".txt")
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", name, err)
	}
	return Parse(name, data)
}

// Available lists the embedded list names.
func Available() []string {
	var out []string
	entries, err := embedded.ReadDir("data")
	if err != nil {
		return out
	}
	for _, e := range entries {
		base := strings.TrimPrefix(e.Name(), "IP.")
		out = append(out, strings.TrimSuffix(base, ".txt"))
	}
	return out
}

// FilterByRegion keeps entries whose location matches one of the region
// filter keys (e.g. "telecom", "hk"). Empty keys keep everything.
func (l *List) FilterByRegion(keys ...string) *List {
	if len(keys) == 0 {
		return l
	}
	var kws []string
	for _, k := range keys {
		for _, f := range RegionFilters {
			if f.Key == k {
				kws = append(kws, f.Keywords...)
			}
		}
	}
	if len(kws) == 0 {
		return l
	}
	out := &List{Name: l.Name}
	for _, e := range l.Entries {
		if containsAny(e.Location, kws) {
			out.Entries = append(out.Entries, e)
		}
	}
	return out
}

// FilterByLocation keeps entries whose location contains the text.
func (l *List) FilterByLocation(text string) *List {
	if text == "" {
		return l
	}
	out := &List{Name: l.Name}
	for _, e := range l.Entries {
		if strings.Contains(e.Location, text) {
			out.Entries = append(out.Entries, e)
		}
	}
	return out
}

func containsAny(s string, subs []string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}
