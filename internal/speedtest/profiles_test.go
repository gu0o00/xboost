package speedtest

import "testing"

func TestLookupProfile(t *testing.T) {
	for _, c := range []Profile{
		{"Akamai", "AkamaiV2", "http://xvcf1.xboxlive.com/Z/routing/extraextralarge.txt"},
		{"XboxCn1", "XboxCn1", "http://assets1.xboxlive.cn/Z/routing/extraextralarge.txt"},
		{"XboxCn2", "XboxCn2", "http://dlassets.xboxlive.cn/public/content/0044aef3-bd7e-4478-8782-6191546dcd9a/f6585e19-765c-49c3-ba77-326c3766e05a/1.0.4.0.60281fce-b9c0-49f6-a2b6-027abad22637/ACBF_1.0.4.0_x64__b6krnev7r9sf8"},
		{"XboxApp", "XboxApp", "http://dl.delivery.mp.microsoft.com/filestreamingservice/files/efaef2c2-4a7e-4b53-a812-9ce63a755387?P1=1735689600&P2=404&P3=2&P4=xXXXXX"},
	} {
		got, ok := LookupProfile(c.ID)
		if !ok || got != c {
			t.Errorf("LookupProfile(%q) = %+v, %v; want %+v", c.ID, got, ok, c)
		}
	}
	if _, ok := LookupProfile("XboxGlobal"); ok {
		t.Error("XboxGlobal must reuse the Akamai profile")
	}
}
