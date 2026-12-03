// Package redir implements the HTTP :80 302 redirect server. The table is
// ported from TcpConnectionListener.cs lines 449-531 with the
// "show game links" and local-upload branches removed (v1 scope).
package redir

// RedirectTarget maps a Host header to its redirect target, applying the
// zh-CN region conditional like the original (com→cn jumps only in
// simplified-Chinese mode). ok=false means 404.
func RedirectTarget(host, region string) (target string, ok bool) {
	zh := region == "zh-CN"
	switch host {
	case "xvcf1.xboxlive.com", "assets1.xboxlive.com", "d1.xboxlive.com":
		if zh {
			return "assets1.xboxlive.cn", true
		}
	case "xvcf2.xboxlive.com", "assets2.xboxlive.com", "d2.xboxlive.com":
		return "assets2.xboxlive.cn", true
	case "dlassets.xboxlive.com":
		if zh {
			return "dlassets.xboxlive.cn", true
		}
	case "dlassets2.xboxlive.com":
		return "dlassets2.xboxlive.cn", true
	case "5.xb.delivery.microsoft.com", "assets1.xboxlive.com.edgesuite.net",
		"cl-glcb907925.gcdn.co", "fg.microsoft.map.fastly.net":
		if zh {
			return "assets2.xboxlive.cn", true
		}
	}
	return "", false
}
