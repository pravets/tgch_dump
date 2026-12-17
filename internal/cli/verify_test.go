package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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

func TestVerifyInviteLinkErrorsClearlyOffline(t *testing.T) {
	dir := t.TempDir()
	cfg, err := Parse([]string{"verify", "--out", dir, "https://t.me/+AbCdEf"})
	if err != nil {
		t.Fatalf("parse verify invite: %v", err)
	}
	if err := Run(cfg); err == nil {
		t.Fatal("expected invite link to be rejected by offline verify")
	} else if !strings.Contains(err.Error(), "invite") || !strings.Contains(err.Error(), "offline") {
		t.Fatalf("unclear invite error: %v", err)
	}
}

func TestVerifyNonexistentSlug(t *testing.T) {
	dir := t.TempDir()
	s, _ := store.Open(dir)
	problems := Verify(s, "nope")
	if len(problems) == 0 {
		t.Fatal("expected problems for nonexistent slug")
	}
	if !strings.Contains(problems[0], "state.json missing") {
		t.Fatalf("unexpected problem: %v", problems)
	}
}

func TestVerifyMissingState(t *testing.T) {
	dir := t.TempDir()
	s, _ := store.Open(dir)
	chDir := s.ChannelDir("ch")
	os.MkdirAll(filepath.Join(chDir, "posts"), 0o755)
	os.WriteFile(filepath.Join(chDir, "posts", "1.md"), []byte("---\nid: 1\ndate: 2026-01-01T00:00:00Z\nsource: ch\n---\n\nhi\n"), 0o644)

	problems := Verify(s, "ch")
	if len(problems) == 0 {
		t.Fatal("expected missing state.json to be reported")
	}
	if !strings.Contains(problems[0], "state.json missing") {
		t.Fatalf("unexpected problem: %v", problems)
	}
}

func TestVerifyStateHasMissingPost(t *testing.T) {
	dir := t.TempDir()
	s, _ := store.Open(dir)
	chDir := s.ChannelDir("ch")
	os.MkdirAll(filepath.Join(chDir, "posts"), 0o755)
	os.WriteFile(filepath.Join(chDir, "posts", "1.md"), []byte("---\nid: 1\ndate: 2026-01-01T00:00:00Z\nsource: ch\n---\n\nhi\n"), 0o644)
	os.WriteFile(filepath.Join(chDir, "posts", "1.json"), []byte(`[{"@type":"message","id":1}]`), 0o644)
	h := sha256Hex([]byte(`[{"@type":"message","id":1}]`))
	st := store.State{SchemaVersion: 1, LastMessageID: 2, Hashes: map[string]string{
		"1": h,
		"2": h,
	}}
	data, _ := json.Marshal(st)
	os.WriteFile(filepath.Join(chDir, "state.json"), data, 0o644)

	problems := Verify(s, "ch")
	if len(problems) == 0 {
		t.Fatal("expected state hash entry for missing post to be reported")
	}
	found := false
	for _, p := range problems {
		if strings.Contains(p, "post 2 listed in state") {
			found = true
		}
	}
	if !found {
		t.Fatalf("unexpected problems: %v", problems)
	}
}

func TestVerifyPostWithoutHashEntry(t *testing.T) {
	dir := t.TempDir()
	s, _ := store.Open(dir)
	chDir := s.ChannelDir("ch")
	os.MkdirAll(filepath.Join(chDir, "posts"), 0o755)
	os.WriteFile(filepath.Join(chDir, "posts", "1.md"), []byte("---\nid: 1\ndate: 2026-01-01T00:00:00Z\nsource: ch\n---\n\nhi\n"), 0o644)
	os.WriteFile(filepath.Join(chDir, "posts", "1.json"), []byte(`[{"@type":"message","id":1}]`), 0o644)
	st := store.State{SchemaVersion: 1, LastMessageID: 1, Hashes: map[string]string{}}
	data, _ := json.Marshal(st)
	os.WriteFile(filepath.Join(chDir, "state.json"), data, 0o644)

	problems := Verify(s, "ch")
	if len(problems) == 0 {
		t.Fatal("expected unindexed post to be reported")
	}
	found := false
	for _, p := range problems {
		if strings.Contains(p, "not indexed in state") {
			found = true
		}
	}
	if !found {
		t.Fatalf("unexpected problems: %v", problems)
	}
}
