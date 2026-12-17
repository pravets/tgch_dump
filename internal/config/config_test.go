package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefault(t *testing.T) {
	c := Default()
	if !c.MediaEnabled() || c.Dump.Rescan != 100 || c.Dump.Interval != 600 || c.Dump.Progress != "auto" {
		t.Fatalf("bad defaults: %+v", c)
	}
	if c.Proxy.Addr != "" || c.Proxy.Secret != "" {
		t.Fatalf("proxy defaults must be empty: %+v", c.Proxy)
	}
}

func TestLoadProxy(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	os.WriteFile(p, []byte(`
proxy:
  addr: "proxy.example.com:443"
  secret: "dd0123456789abcdef0123456789abcdef"
`), 0o600)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.Proxy.Addr != "proxy.example.com:443" || c.Proxy.Secret != "dd0123456789abcdef0123456789abcdef" {
		t.Fatalf("proxy: %+v", c.Proxy)
	}
}

func TestLoadYAML(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	os.WriteFile(p, []byte(`
telegram:
  api_id: 12345
  api_hash: "abc"
  phone: "+799****1122"
session_dir: /tmp/s
out: /tmp/o
channels: ["@a", "@b"]
dump:
  media: false
  limit: 5
  rescan: 20
  interval: 60
  progress: bar
`), 0o600)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.Telegram.APIID != 12345 || c.Telegram.APIHash != "abc" || c.Telegram.Phone != "+799****1122" {
		t.Fatalf("telegram: %+v", c.Telegram)
	}
	if c.SessionDir != "/tmp/s" || c.Out != "/tmp/o" || len(c.Channels) != 2 {
		t.Fatalf("top: %+v", c)
	}
	if c.MediaEnabled() || c.Dump.Limit != 5 || c.Dump.Rescan != 20 || c.Dump.Interval != 60 || c.Dump.Progress != "bar" {
		t.Fatalf("dump: %+v", c.Dump)
	}
}

func TestLoadErrors(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "nope.yaml")); err == nil {
		t.Fatal("missing explicit config must error")
	}
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.yaml")
	os.WriteFile(bad, []byte("telegram:\n  api_id: notanint\n"), 0o600)
	if _, err := Load(bad); err == nil {
		t.Fatal("bad yaml must error")
	}
	unknown := filepath.Join(dir, "unknown.yaml")
	os.WriteFile(unknown, []byte("wat: 1\n"), 0o600)
	if _, err := Load(unknown); err == nil || !strings.Contains(err.Error(), "wat") {
		t.Fatalf("unknown field must error, got %v", err)
	}
}

func TestLoadEmptyPathUsesDefaultsWhenMissing(t *testing.T) {
	// default path missing is not an error
	c, err := Load("")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.Dump.Progress == "" {
		// Load("") may return Default() when no file found
		t.Fatal("expected defaults")
	}
}
