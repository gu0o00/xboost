package webui

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"xboost/internal/rules"
)

func TestServiceCatalog(t *testing.T) {
	server := New(testApp(t), testAuthority, testPassword, false)
	server.RegisterServices()
	var catalog struct {
		Services []struct {
			Key           string   `json:"key"`
			Label         string   `json:"label"`
			Description   string   `json:"description"`
			Hosts         []string `json:"hosts"`
			RedirectHosts []string `json:"redirect_hosts"`
			BlockedHosts  []string `json:"blocked_hosts"`
			Profile       *string  `json:"profile"`
		} `json:"services"`
		Carriers []string `json:"carriers"`
		Regions  []string `json:"regions"`
	}
	for _, auth := range []bool{false, true} {
		req := httptest.NewRequest("GET", "/api/v1/services", nil)
		req.Host = testAuthority
		if auth {
			req.Header.Set("Authorization", testAuth)
		}
		rr := httptest.NewRecorder()
		server.Handler().ServeHTTP(rr, req)
		if !auth {
			if rr.Code != 401 {
				t.Fatalf("unauthenticated catalog: %d", rr.Code)
			}
			continue
		}
		if rr.Code != 200 {
			t.Fatalf("catalog: %d %s", rr.Code, rr.Body)
		}
		if strings.Contains(rr.Body.String(), "http://") || strings.Contains(rr.Body.String(), "https://") {
			t.Fatal("catalog disclosed test URLs")
		}
		if err := json.Unmarshal(rr.Body.Bytes(), &catalog); err != nil {
			t.Fatal(err)
		}
	}
	keys := rules.Keys()
	if len(catalog.Services) != len(keys) {
		t.Fatalf("catalog service count %d want %d", len(catalog.Services), len(keys))
	}
	for i, key := range keys {
		got := catalog.Services[i]
		rule := rules.ByKey(key)
		if got.Key != key || got.Label == "" || got.Description == "" {
			t.Errorf("missing service description: %+v", got)
		}
		if got.Hosts == nil || got.RedirectHosts == nil || got.BlockedHosts == nil || !slices.Equal(got.Hosts, rule.Hosts) || !slices.Equal(got.RedirectHosts, rule.Redirects) || !slices.Equal(got.BlockedHosts, rule.Blacklist) {
			t.Errorf("domain groups incorrect for %s: %+v", key, got)
		}
		if key == "XboxApp" {
			if got.Profile != nil {
				t.Error("XboxApp must not expose the unverified test profile")
			}
		} else {
			want := key
			if key == "XboxGlobal" {
				want = "Akamai"
			}
			if got.Profile == nil || *got.Profile != want {
				t.Errorf("incorrect benchmark profile for %s", key)
			}
		}
	}
	if !slices.Equal(catalog.Carriers, []string{"telecom", "unicom", "mobile"}) || !slices.Equal(catalog.Regions, []string{"hk", "tw", "jp", "kr", "sg"}) {
		t.Fatalf("mixed or incomplete filters: %v / %v", catalog.Carriers, catalog.Regions)
	}
}
