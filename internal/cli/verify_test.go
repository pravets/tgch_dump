package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/pravets/tgch_dump/internal/store"
)

func TestVerifyDetectsMissingMedia(t *testing.T) {
	dir := t.TempDir()
	s, _ := store.Open(dir)
	chDir := s.ChannelDir("ch")
	os.MkdirAll(filepath.Join(chDir, "posts"), 0o755)
	os.WriteFile(filepath.Join(chDir, "posts", "1.md"), []byte("---\nid: 1\ndate: 2026-01-01T00:00:00Z\nsource: ch\nmedia:\n  - file_id: 5\n    type: photo\n    file: media/1/5.jpg\n---\n\nhi\n"), 0o644)
	os.WriteFile(filepath.Join(chDir, "posts", "1.json"), []byte(`[{"@type":"message","id":1}]`), 0o644)
	h := sha256Hex([]byte(`[{"@type":"message","id":1}]`))
	st := store.State{SchemaVersion: 1, LastMessageID: 1, Hashes: map[string]string{"1": h}}
	data, _ := json.Marshal(st)
	os.WriteFile(filepath.Join(chDir, "state.json"), data, 0o644)

	problems := Verify(s, "ch")
	if len(problems) == 0 {
		t.Fatal("expected missing media to be reported")
	}
}

func TestRunVerifyOffline(t *testing.T) {
	t.Setenv("TG_APP_ID", "")
	t.Setenv("TG_APP_HASH", "")
	dir := t.TempDir()
	s, _ := store.Open(dir)
	chDir := s.ChannelDir("ch")
	os.MkdirAll(filepath.Join(chDir, "posts"), 0o755)
	os.WriteFile(filepath.Join(chDir, "posts", "1.md"), []byte("---\nid: 1\ndate: 2026-01-01T00:00:00Z\nsource: ch\n---\n\nhi\n"), 0o644)
	os.WriteFile(filepath.Join(chDir, "posts", "1.json"), []byte(`[{"@type":"message","id":1}]`), 0o644)
	h := sha256Hex([]byte(`[{"@type":"message","id":1}]`))
	st := store.State{SchemaVersion: 1, LastMessageID: 1, Hashes: map[string]string{"1": h}}
	data, _ := json.Marshal(st)
	os.WriteFile(filepath.Join(chDir, "state.json"), data, 0o644)

	cfg, err := Parse([]string{"verify", "--out", dir, "@ch"})
	if err != nil {
		t.Fatalf("parse verify without credentials: %v", err)
	}
	if cfg.Channels[0] != "@ch" {
		t.Fatalf("unexpected channels: %+v", cfg.Channels)
	}
	if err := Run(cfg); err != nil {
		t.Fatalf("offline verify failed: %v", err)
	}

	if err := os.Remove(filepath.Join(chDir, "posts", "1.json")); err != nil {
		t.Fatal(err)
	}
	if err := Run(cfg); err == nil {
		t.Fatal("expected verify to fail on missing raw json")
	}
}
