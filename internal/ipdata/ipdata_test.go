package ipdata

import (
	"os"
	"path/filepath"
	"testing"
)

const sample = `XboxCn1

114.105.125.22	(中国安徽阜阳 电信)
223.244.6.100	(中国安徽合肥 电信)
240e:95a:4000::3013	(中国安徽合肥 电信)
103.10.24.1	(Hong Kong)
`

func TestParse(t *testing.T) {
	l, err := Parse("XboxCn1", []byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Entries) != 4 {
		t.Fatalf("want 4 entries, got %d", len(l.Entries))
	}
	if l.Entries[0].Location != "中国安徽阜阳 电信" {
		t.Errorf("location parse: %q", l.Entries[0].Location)
	}
	if l.Entries[2].IP.String() != "240e:95a:4000::3013" {
		t.Errorf("v6 parse: %q", l.Entries[2].IP.String())
	}
}

func TestFilterByRegion(t *testing.T) {
	l, _ := Parse("t", []byte(sample))
	telecom := l.FilterByRegion("telecom")
	if len(telecom.Entries) != 3 { // 阜阳电信 + 合肥电信 x2
		t.Errorf("telecom filter: %d", len(telecom.Entries))
	}
	hk := l.FilterByRegion("hk")
	if len(hk.Entries) != 1 {
		t.Errorf("hk filter: %d", len(hk.Entries))
	}
	none := l.FilterByRegion("jp")
	if len(none.Entries) != 0 {
		t.Errorf("jp filter should be empty: %d", len(none.Entries))
	}
	all := l.FilterByRegion()
	if len(all.Entries) != 4 {
		t.Errorf("no filter: %d", len(all.Entries))
	}
}

func TestFilterByLocation(t *testing.T) {
	l, _ := Parse("t", []byte(sample))
	got := l.FilterByLocation("合肥")
	if len(got.Entries) != 2 {
		t.Errorf("location text filter: %d", len(got.Entries))
	}
}

func TestLoadEmbedded(t *testing.T) {
	l, err := Load("", "XboxCn1")
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Entries) < 10 {
		t.Errorf("embedded XboxCn1 suspiciously small: %d", len(l.Entries))
	}
}

func TestLoadPrefersDataDir(t *testing.T) {
	dir := t.TempDir()
	ipDir := filepath.Join(dir, "IP")
	if err := os.MkdirAll(ipDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ipDir, "IP.XboxCn1.txt"), []byte(sample), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := Load(dir, "XboxCn1")
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Entries) != 4 {
		t.Errorf("data dir file should win: %d", len(l.Entries))
	}
}

func TestAvailable(t *testing.T) {
	names := Available()
	want := map[string]bool{}
	for _, n := range []string{"Akamai", "AkamaiV2", "AkamaiV6", "XboxCn1", "XboxCn2", "XboxApp"} {
		want[n] = true
	}
	for _, n := range names {
		delete(want, n)
	}
	if len(want) > 0 {
		t.Errorf("missing embedded lists: %v", want)
	}
}
