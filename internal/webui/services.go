package webui

import (
	"net/http"

	"xboost/internal/ipdata"
	"xboost/internal/rules"
	"xboost/internal/speedtest"
)

type serviceInfo struct {
	Key           string   `json:"key"`
	Label         string   `json:"label"`
	Description   string   `json:"description"`
	Hosts         []string `json:"hosts"`
	RedirectHosts []string `json:"redirect_hosts"`
	BlockedHosts  []string `json:"blocked_hosts"`
	Profile       *string  `json:"profile"`
}

var serviceDescriptions = map[string]string{
	"XboxGlobal": "Xbox 全球下载 CDN；在简体中文地区，未覆盖的部分域名可能通过本机跳转。",
	"XboxCn1":    "Xbox 中国下载 CDN 第 1 组，对应 assets 与 d 系列域名。",
	"XboxCn2":    "Xbox 中国下载 CDN 第 2 组，对应 dlassets 系列域名。",
	"XboxApp":    "Windows 微软商店应用下载，与主机游戏下载走不同的域名组。",
}

func benchmarkProfile(service string) (speedtest.Profile, bool) {
	switch service {
	case "XboxGlobal":
		return speedtest.LookupProfile("Akamai")
	case "XboxCn1", "XboxCn2":
		return speedtest.LookupProfile(service)
	default:
		return speedtest.Profile{}, false
	}
}

func (s *Server) RegisterServices() {
	catalog := struct {
		Services []serviceInfo `json:"services"`
		Carriers []string      `json:"carriers"`
		Regions  []string      `json:"regions"`
	}{
		Services: make([]serviceInfo, 0, len(rules.Services)),
		Regions:  make([]string, 0, len(ipdata.RegionFilters)),
	}
	for _, rule := range rules.Services {
		info := serviceInfo{
			Key: rule.Key, Label: rule.Description, Description: serviceDescriptions[rule.Key],
			Hosts: append([]string{}, rule.Hosts...), RedirectHosts: append([]string{}, rule.Redirects...),
			BlockedHosts: append([]string{}, rule.Blacklist...),
		}
		if profile, ok := benchmarkProfile(rule.Key); ok {
			info.Profile = &profile.ID
		}
		catalog.Services = append(catalog.Services, info)
	}
	for _, region := range ipdata.RegionFilters {
		if speedtest.IsCarrierKey(region.Key) {
			catalog.Carriers = append(catalog.Carriers, region.Key)
		} else {
			catalog.Regions = append(catalog.Regions, region.Key)
		}
	}
	s.api.HandleFunc("GET /api/v1/services", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, catalog)
	})
}
