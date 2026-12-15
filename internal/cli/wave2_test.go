package cli

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/pravets/tgch_dump/internal/store"
	"github.com/pravets/tgch_dump/internal/tgclient"
)

func TestCheckChannelIdentityRejectsMismatch(t *testing.T) {
	if err := checkChannelIdentity(&store.State{ChannelID: 42}, tgclient.Channel{ID: 42}); err != nil {
		t.Fatalf("matching channel id rejected: %v", err)
	}
	if err := checkChannelIdentity(&store.State{}, tgclient.Channel{ID: 42}); err != nil {
		t.Fatalf("empty state rejected: %v", err)
	}
	if err := checkChannelIdentity(&store.State{ChannelID: 42}, tgclient.Channel{}); err != nil {
		t.Fatalf("unknown resolved channel id rejected: %v", err)
	}
	err := checkChannelIdentity(&store.State{ChannelID: 42}, tgclient.Channel{ID: 43})
	if err == nil {
		t.Fatal("expected mismatch error")
	}
	if !strings.Contains(err.Error(), "42") || !strings.Contains(err.Error(), "43") {
		t.Fatalf("error does not identify both channel ids: %v", err)
	}
}

func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	defer func() { os.Stderr = old }()
	fn()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(r)
	r.Close()
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestParseHelpAndErrorsHideEnvSecrets(t *testing.T) {
	isolateConfig(t)
	const apiHash = "secret-api-hash-123"
	const password = "secret-pass-456"
	const phone = "+79990001122"
	t.Setenv("TG_APP_ID", "123")
	t.Setenv("TG_APP_HASH", apiHash)
	t.Setenv("TG_PHONE", phone)
	t.Setenv("TG_PASSWORD", password)

	for _, args := range [][]string{
		{"dump", "--help"},
		{"dump", "--not-a-flag"},
		{"dump", "--out", "/tmp/arch", "--help"},
	} {
		out := captureStderr(t, func() {
			_, _ = Parse(args)
		})
		for _, secret := range []string{apiHash, password, phone} {
			if strings.Contains(out, secret) {
				t.Fatalf("usage for %v leaked %q:\n%s", args, secret, out)
			}
		}
	}

	// Env values still apply after parsing, and flags still win.
	cfg, err := Parse([]string{"dump", "--out", "/tmp/arch", "@ch"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AppID != 123 || cfg.AppHash != apiHash || cfg.Phone != phone || cfg.Password != password {
		t.Fatalf("env values not applied: %+v", cfg)
	}
	cfg, err = Parse([]string{"dump", "--out", "/tmp/arch", "--password", "cli-pass", "--app-hash", "cli-hash", "@ch"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AppHash != "cli-hash" || cfg.Password != "cli-pass" {
		t.Fatalf("cli flags did not beat env: %+v", cfg)
	}
}
