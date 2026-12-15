package cli

import "testing"

func TestParseDumpArgs(t *testing.T) {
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
	if _, err := Parse([]string{"dump", "@x"}); err == nil {
		t.Fatal("expected error for missing --out")
	}
}

func TestRejectsFlagsAfterChannels(t *testing.T) {
	t.Setenv("TG_APP_ID", "123")
	t.Setenv("TG_APP_HASH", "abc")
	if _, err := Parse([]string{"dump", "@a", "--limit", "5"}); err == nil {
		t.Fatal("expected error for flags after channels")
	}
}

func TestParseUnknownCommand(t *testing.T) {
	if _, err := Parse([]string{"wat"}); err == nil {
		t.Fatal("expected error for unknown command")
	}
}
