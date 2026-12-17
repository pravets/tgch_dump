package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pravets/tgch_dump/internal/model"
)

func TestWriteReadPostAndDelete(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	p := model.Post{
		ID:        10,
		Date:      time.Unix(1700000000, 0).UTC(),
		Source:    "pravets_it",
		Views:     7,
		Reactions: []model.Reaction{{Emoji: "🔥", Count: 2}},
		Media:     []model.Media{{FileID: 5, Type: "photo", File: "media/10/5.jpg", MIME: "image/jpeg"}},
		Body:      "**hi**",
	}
	raw := []byte(`[{"@type":"message","id":10}]`)
	if err := s.WritePost("pravets_it", p, raw); err != nil {
		t.Fatal(err)
	}
	md, _ := os.ReadFile(filepath.Join(s.ChannelDir("pravets_it"), "posts", "10.md"))
	if !strings.Contains(string(md), "id: 10") || !strings.Contains(string(md), "**hi**") {
		t.Fatalf("bad md: %s", md)
	}
	got, gotRaw, err := s.ReadPost("pravets_it", 10)
	if err != nil {
		t.Fatal(err)
	}
	if got.Views != 7 || len(got.Reactions) != 1 || string(gotRaw) != string(raw) {
		t.Fatalf("bad read: %+v raw=%s", got, gotRaw)
	}
	if err := s.MarkDeleted("pravets_it", 10); err != nil {
		t.Fatal(err)
	}
	md, _ = os.ReadFile(filepath.Join(s.ChannelDir("pravets_it"), "posts", "10.md"))
	if !strings.Contains(string(md), "deleted: true") || !strings.Contains(string(md), "#deleted") {
		t.Fatalf("delete not marked: %s", md)
	}
	if err := s.MarkDeleted("pravets_it", 10); err != nil {
		t.Fatalf("second mark should be idempotent: %v", err)
	}
}

func TestStateRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(dir)
	want := State{SchemaVersion: 1, ChannelID: 42, AccessHash: 99, Username: "pravets_it", LastMessageID: 15, Hashes: map[string]string{"10": "abc"}}
	if err := s.SaveState("pravets_it", want); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadState("pravets_it")
	if err != nil {
		t.Fatal(err)
	}
	if got.ChannelID != 42 || got.LastMessageID != 15 || got.Hashes["10"] != "abc" {
		t.Fatalf("bad state: %+v", got)
	}
	// missing state => zero value, no error
	got, err = s.LoadState("nope")
	if err != nil || got.LastMessageID != 0 {
		t.Fatalf("expected zero state, got %+v err=%v", got, err)
	}
}
