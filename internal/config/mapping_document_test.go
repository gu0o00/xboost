package config

import (
	"strings"
	"testing"
)

func TestMappingDocumentPreservesUntouchedFields(t *testing.T) {
	data := []byte(`# keep me
log_file: /tmp/xboost-example.log
region: en
web:
  password: test-only # keep this too
doh: {enabled: true, url: 'https://example.invalid/query'}
service_ips:
  XboxCn1: '192.0.2.10' # keep the override comment
  PrivateRule: '192.0.2.99'
`)
	next, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	next.ServiceIPs["XboxCn1"] = "192.0.2.41"
	next.SRVBlock = false
	out, err := RewriteMappingDocument(data, next)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode(out)
	if err != nil {
		t.Fatal(err)
	}
	if got.ServiceIP("XboxCn1") != "192.0.2.41" || got.SRVBlock || got.Web.Password != "test-only" || got.ServiceIP("PrivateRule") != "192.0.2.99" || got.LogFile != "/tmp/xboost-example.log" || !got.DoH.Enabled || got.DoH.URL != "https://example.invalid/query" {
		t.Fatal("rewriting modified unrelated settings or dropped a mapping")
	}
	for _, comment := range []string{"# keep me", "# keep this too", "# keep the override comment"} {
		if !strings.Contains(string(out), comment) {
			t.Errorf("lost %q", comment)
		}
	}
	for _, yaml := range []string{
		"region: en\n---\nregion: en\n",
		"region: en\nregion: zh-CN\n",
		"service_ips: &base {XboxCn1: '192.0.2.1'}\n",
		"akamai_cdn_ip: &same '192.0.2.99'\nservice_ips: {XboxCn1: *same}\n",
		"service_ips:\n  <<: {XboxCn1: '192.0.2.1'}\n",
	} {
		if _, err := RewriteMappingDocument([]byte(yaml), next); err == nil {
			t.Errorf("unsafe document accepted: %s", yaml)
		}
	}
}
