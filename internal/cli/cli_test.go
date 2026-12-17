package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pravets/tgch_dump/internal/store"
	"github.com/pravets/tgch_dump/internal/tgclient"
)

// isolateConfig points the OS config lookup at a fresh temp dir so tests never
// read the host's real config file.
func isolateConfig(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
}

func TestParseDumpArgs(t *testing.T) {
	isolateConfig(t)
	t.Setenv("TG_APP_ID", "123")
	t.Setenv("TG_APP_HASH", "abc")
	cfg, err := Parse([]string{"dump", "--out", "/tmp/arch", "--media", "--limit", "5", "@pravets_it", "@other"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Command != "dump" || cfg.Out != "/tmp/arch" || !cfg.Media || cfg.Limit != 5 {
		t.Fatalf("unexpected cfg: %+v", cfg)
	}
	if len(cfg.Channels) != 2 || cfg.Channels[0] != "@pravets_it" || cfg.Channels[1] != "@other" {
		t.Fatalf("unexpected channels: %+v", cfg.Channels)
	}
}

func TestParseRequiresOut(t *testing.T) {
	isolateConfig(t)
	if _, err := Parse([]string{"dump", "@x"}); err == nil {
		t.Fatal("expected error for missing --out")
	}
}

func TestRejectsFlagsAfterChannels(t *testing.T) {
	isolateConfig(t)
	t.Setenv("TG_APP_ID", "123")
	t.Setenv("TG_APP_HASH", "abc")
	_, err := Parse([]string{"dump", "--out", "/tmp/arch", "@a", "--limit", "5"})
	if err == nil {
		t.Fatal("expected error for flags after channels")
	}
	if !strings.Contains(err.Error(), "flags must precede channels") {
		t.Fatalf("err = %v", err)
	}
}

func TestParseUnknownCommand(t *testing.T) {
	isolateConfig(t)
	if _, err := Parse([]string{"wat"}); err == nil {
		t.Fatal("expected error for unknown command")
	}
}

func TestParseVerifyNeedsNoCredentials(t *testing.T) {
	isolateConfig(t)
	t.Setenv("TG_APP_ID", "")
	t.Setenv("TG_APP_HASH", "")
	cfg, err := Parse([]string{"verify", "--out", "/tmp/arch", "@ch"})
	if err != nil {
		t.Fatalf("verify should not require api credentials: %v", err)
	}
	if cfg.Command != "verify" || len(cfg.Channels) != 1 {
		t.Fatalf("unexpected cfg: %+v", cfg)
	}
	if _, err := Parse([]string{"verify", "@ch"}); err == nil {
		t.Fatal("verify still requires --out")
	}
	if _, err := Parse([]string{"dump", "--out", "/tmp/arch", "@ch"}); err == nil {
		t.Fatal("dump requires api credentials")
	}
}

func TestParseLoginRequiresSessionDir(t *testing.T) {
	isolateConfig(t)
	t.Setenv("TG_APP_ID", "123")
	t.Setenv("TG_APP_HASH", "abc")
	if _, err := Parse([]string{"login"}); err == nil {
		t.Fatal("expected error when neither --session nor --out is given")
	}
	cfg, err := Parse([]string{"login", "--session", "/tmp/s"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SessionDir != "/tmp/s" {
		t.Fatalf("unexpected session dir: %q", cfg.SessionDir)
	}
	cfg, err = Parse([]string{"login", "--out", "/tmp/arch"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SessionDir != "/tmp/arch/.session" {
		t.Fatalf("expected session under --out, got %q", cfg.SessionDir)
	}
}

func TestParseConfigDefaultsAndOverride(t *testing.T) {
	isolateConfig(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	os.WriteFile(cfgPath, []byte(`
telegram: {api_id: 111, api_hash: "cfg"}
out: /cfg/out
channels: ["@fromcfg"]
dump: {limit: 7, rescan: 33, interval: 77, progress: bar, media: false}
`), 0o600)
	t.Setenv("TG_APP_HASH", "")
	t.Setenv("TG_APP_ID", "")
	cfg, err := Parse([]string{"dump", "--config", cfgPath, "--limit", "2"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AppID != 111 || cfg.AppHash != "cfg" || cfg.Out != "/cfg/out" {
		t.Fatalf("config not applied: %+v", cfg)
	}
	if cfg.Limit != 2 || cfg.Rescan != 33 || cfg.Interval != 77 || cfg.Progress != "bar" || cfg.Media {
		t.Fatalf("precedence wrong: %+v", cfg)
	}
	if len(cfg.Channels) != 1 || cfg.Channels[0] != "@fromcfg" {
		t.Fatalf("channels: %+v", cfg.Channels)
	}
	// CLI positional channels override config channels
	cfg, err = Parse([]string{"dump", "--config", cfgPath, "--out", "/x", "@cli"})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Channels) != 1 || cfg.Channels[0] != "@cli" {
		t.Fatalf("channels override: %+v", cfg.Channels)
	}
	// ENV beats config, flag beats ENV
	t.Setenv("TG_APP_ID", "222")
	cfg, err = Parse([]string{"dump", "--config", cfgPath})
	if err != nil || cfg.AppID != 222 {
		t.Fatalf("env precedence: %+v err=%v", cfg, err)
	}
	cfg, err = Parse([]string{"dump", "--config", cfgPath, "--app-id", "333"})
	if err != nil || cfg.AppID != 333 {
		t.Fatalf("flag precedence: %+v err=%v", cfg, err)
	}
}

func TestParseProxyFromConfigAndFlags(t *testing.T) {
	isolateConfig(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	os.WriteFile(cfgPath, []byte(`
telegram: {api_id: 111, api_hash: "cfg"}
out: /cfg/out
channels: ["@fromcfg"]
proxy:
  addr: proxy.cfg:443
  secret: dd0123456789abcdef0123456789abcdef
`), 0o600)
	cfg, err := Parse([]string{"dump", "--config", cfgPath})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ProxyAddr != "proxy.cfg:443" || cfg.ProxySecret != "dd0123456789abcdef0123456789abcdef" {
		t.Fatalf("proxy from config: addr=%q secret=%q", cfg.ProxyAddr, cfg.ProxySecret)
	}
	cfg, err = Parse([]string{"dump", "--config", cfgPath, "--proxy", "proxy.cli:8443", "--proxy-secret", "00112233445566778899aabbccddeeff"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ProxyAddr != "proxy.cli:8443" || cfg.ProxySecret != "00112233445566778899aabbccddeeff" {
		t.Fatalf("proxy flag override: addr=%q secret=%q", cfg.ProxyAddr, cfg.ProxySecret)
	}
	// No proxy by default.
	cfg, err = Parse([]string{"verify", "--out", "/tmp/a", "@ch"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ProxyAddr != "" || cfg.ProxySecret != "" {
		t.Fatalf("unexpected default proxy: %+v", cfg)
	}
}

func TestParseProxyValidation(t *testing.T) {
	isolateConfig(t)
	t.Setenv("TG_APP_ID", "123")
	t.Setenv("TG_APP_HASH", "abc")
	cases := []struct {
		name string
		args []string
		want []string
	}{
		{"addr without secret", []string{"dump", "--out", "/tmp/arch", "--proxy", "p:443", "@ch"}, []string{"--proxy", "--proxy-secret"}},
		{"secret without addr", []string{"dump", "--out", "/tmp/arch", "--proxy-secret", "00112233445566778899aabbccddeeff", "@ch"}, []string{"--proxy", "--proxy-secret"}},
		{"invalid hex", []string{"dump", "--out", "/tmp/arch", "--proxy", "p:443", "--proxy-secret", "zzzz", "@ch"}, []string{"proxy-secret"}},
		{"odd hex", []string{"dump", "--out", "/tmp/arch", "--proxy", "p:443", "--proxy-secret", "dd0", "@ch"}, []string{"proxy-secret"}},
	}
	for _, tc := range cases {
		_, err := Parse(tc.args)
		if err == nil {
			t.Fatalf("%s: expected error", tc.name)
		}
		for _, w := range tc.want {
			if !strings.Contains(err.Error(), w) {
				t.Fatalf("%s: err %q does not mention %q", tc.name, err, w)
			}
		}
	}
	// Valid forms: simple, dd, ee with and without fake-TLS domain.
	for _, secret := range []string{
		"00112233445566778899aabbccddeeff",
		"dd00112233445566778899aabbccddeeff",
		"ee00112233445566778899aabbccddeeff",
		"ee00112233445566778899aabbccddeeff6578616d706c652e636f6d",
	} {
		cfg, err := Parse([]string{"dump", "--out", "/tmp/arch", "--proxy", "p:443", "--proxy-secret", secret, "@ch"})
		if err != nil {
			t.Fatalf("secret %q rejected: %v", secret, err)
		}
		if cfg.ProxyAddr != "p:443" || cfg.ProxySecret != secret {
			t.Fatalf("secret %q: cfg=%+v", secret, cfg)
		}
	}
	// Invalid proxy in config must be rejected too.
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	os.WriteFile(cfgPath, []byte("proxy: {addr: p:443}\n"), 0o600)
	if _, err := Parse([]string{"dump", "--config", cfgPath, "--out", "/tmp/arch", "@ch"}); err == nil || !strings.Contains(err.Error(), "--proxy-secret") {
		t.Fatalf("incomplete config proxy: %v", err)
	}
}

func TestParseVerifyOfflineWithConfig(t *testing.T) {
	isolateConfig(t)
	cfg, err := Parse([]string{"verify", "--out", "/tmp/a", "@pravets_it"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Command != "verify" {
		t.Fatalf("cfg: %+v", cfg)
	}
}

func TestParseExplicitMissingConfigErrors(t *testing.T) {
	isolateConfig(t)
	if _, err := Parse([]string{"dump", "--config", filepath.Join(t.TempDir(), "nope.yaml"), "--out", "/o", "@a"}); err == nil {
		t.Fatal("expected error")
	}
}

func TestParseProgressDefaultsFromConfigAndFlagOverride(t *testing.T) {
	isolateConfig(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	os.WriteFile(cfgPath, []byte(`
telegram: {api_id: 111, api_hash: "cfg"}
out: /cfg/out
channels: ["@fromcfg"]
dump: {progress: bar}
`), 0o600)
	cfg, err := Parse([]string{"dump", "--config", cfgPath})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Progress != "bar" {
		t.Fatalf("progress from config = %q, want bar", cfg.Progress)
	}
	cfg, err = Parse([]string{"dump", "--config", cfgPath, "--progress", "plain"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Progress != "plain" {
		t.Fatalf("progress flag override = %q, want plain", cfg.Progress)
	}
	// Default when nothing is configured is auto.
	cfg, err = Parse([]string{"verify", "--out", "/tmp/a", "@ch"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Progress != "auto" {
		t.Fatalf("default progress = %q, want auto", cfg.Progress)
	}
}

func TestParseProgressRejectsInvalid(t *testing.T) {
	isolateConfig(t)
	t.Setenv("TG_APP_ID", "123")
	t.Setenv("TG_APP_HASH", "abc")
	for _, val := range []string{"bogus", "", "bars"} {
		_, err := Parse([]string{"dump", "--out", "/tmp/arch", "--progress", val, "@ch"})
		if err == nil {
			t.Fatalf("expected error for --progress %q", val)
		}
		if !strings.Contains(err.Error(), "progress") {
			t.Fatalf("err for %q = %v", val, err)
		}
	}
	// Invalid value coming from the config file must be rejected too.
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	os.WriteFile(cfgPath, []byte(`
telegram: {api_id: 111, api_hash: "cfg"}
out: /cfg/out
channels: ["@fromcfg"]
dump: {progress: nope}
`), 0o600)
	if _, err := Parse([]string{"dump", "--config", cfgPath}); err == nil {
		t.Fatal("expected error for invalid progress in config")
	}
}

func TestParseEmptyConfigPathErrors(t *testing.T) {
	isolateConfig(t)
	t.Setenv("TG_APP_ID", "123")
	t.Setenv("TG_APP_HASH", "abc")
	for _, args := range [][]string{
		{"dump", "--config", "", "--out", "/tmp/arch", "@ch"},
		{"dump", "--config=", "--out", "/tmp/arch", "@ch"},
		{"verify", "-config=", "--out", "/tmp/arch", "@ch"},
	} {
		if _, err := Parse(args); err == nil {
			t.Fatalf("expected error for %v", args)
		}
	}
}

func TestApplyChannelMetaFillsEmptyAndPreservesExisting(t *testing.T) {
	var st store.State
	ch := tgclient.Channel{ID: 42, AccessHash: 99, Username: "pravets_it", Title: "Pravets IT"}
	if !applyChannelMeta(&st, ch) {
		t.Fatal("expected state to change when fields were empty")
	}
	if st.ChannelID != 42 || st.AccessHash != 99 || st.Username != "pravets_it" || st.Title != "Pravets IT" {
		t.Fatalf("state = %+v", st)
	}

	// Existing values must be preserved even if the channel now reports
	// different values.
	ch2 := tgclient.Channel{ID: 43, AccessHash: 100, Username: "renamed", Title: "New Title"}
	if applyChannelMeta(&st, ch2) {
		t.Fatalf("expected no change for populated state, got %+v", st)
	}
	if st.ChannelID != 42 || st.AccessHash != 99 || st.Username != "pravets_it" || st.Title != "Pravets IT" {
		t.Fatalf("state overwritten: %+v", st)
	}
}
