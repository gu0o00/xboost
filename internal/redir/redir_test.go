package redir

import "testing"

func TestRedirectTarget(t *testing.T) {
	cases := []struct {
		host   string
		region string
		target string
		ok     bool
	}{
		{"xvcf1.xboxlive.com", "zh-CN", "assets1.xboxlive.cn", true},
		{"assets1.xboxlive.com", "zh-CN", "assets1.xboxlive.cn", true},
		{"d1.xboxlive.com", "zh-CN", "assets1.xboxlive.cn", true},
		{"xvcf1.xboxlive.com", "en", "", false},
		{"xvcf2.xboxlive.com", "en", "assets2.xboxlive.cn", true},
		{"assets2.xboxlive.com", "zh-TW", "assets2.xboxlive.cn", true},
		{"d2.xboxlive.com", "zh-CN", "assets2.xboxlive.cn", true},
		{"dlassets.xboxlive.com", "zh-CN", "dlassets.xboxlive.cn", true},
		{"dlassets.xboxlive.com", "en", "", false},
		{"dlassets2.xboxlive.com", "en", "dlassets2.xboxlive.cn", true},
		{"5.xb.delivery.microsoft.com", "zh-CN", "assets2.xboxlive.cn", true},
		{"5.xb.delivery.microsoft.com", "en", "", false},
		{"assets1.xboxlive.com.edgesuite.net", "zh-CN", "assets2.xboxlive.cn", true},
		{"cl-glcb907925.gcdn.co", "zh-CN", "assets2.xboxlive.cn", true},
		{"fg.microsoft.map.fastly.net", "zh-CN", "assets2.xboxlive.cn", true},
		// v1 exclusions
		{"us.cdn.blizzard.com", "zh-CN", "", false},
		{"dl.delivery.mp.microsoft.com", "zh-CN", "", false},
		{"random.example.com", "zh-CN", "", false},
	}
	for _, c := range cases {
		target, ok := RedirectTarget(c.host, c.region)
		if target != c.target || ok != c.ok {
			t.Errorf("RedirectTarget(%q,%q) = %q,%v want %q,%v", c.host, c.region, target, ok, c.target, c.ok)
		}
	}
}
