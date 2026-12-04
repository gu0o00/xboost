package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSavePrivateWebConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	cfg := Default()
	cfg.Web.Password = "测试: only"
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o", st.Mode().Perm())
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Save(path); err == nil {
		t.Fatal("save to publicly readable existing config succeeded")
	}
}

func TestWebDecodeDoesNotIncludeYAMLValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	const value = "dont-echo-this"
	if err := os.WriteFile(path, []byte("web:\n  port: "+value+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path)
	if err == nil || strings.Contains(err.Error(), value) {
		t.Fatalf("unsafe or missing YAML error: %v", err)
	}
}
