package tgclient

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
)

func TestOpenRequiresSessionDir(t *testing.T) {
	_, err := Open(context.Background(), Options{AppID: 1, AppHash: "hash"})
	if err == nil {
		t.Fatal("expected error for empty session dir")
	}
	if !strings.Contains(err.Error(), "session dir is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestOpenRequiresAPI(t *testing.T) {
	if _, err := Open(context.Background(), Options{SessionDir: t.TempDir()}); err == nil {
		t.Fatal("expected error for missing api_id/api_hash")
	}
	if _, err := Open(context.Background(), Options{AppID: 1, SessionDir: t.TempDir()}); err == nil {
		t.Fatal("expected error for missing api_hash")
	}
}

func TestPromptKeepsBufferedPipedInput(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := w.WriteString("alice\nbob\n"); err != nil {
		t.Fatal(err)
	}
	w.Close()

	oldStdin := os.Stdin
	os.Stdin = r
	defer func() {
		os.Stdin = oldStdin
		stdinOnce = sync.Once{}
		stdinReader = nil
	}()
	stdinOnce = sync.Once{}
	stdinReader = nil

	first, err := prompt("user: ")
	if err != nil {
		t.Fatal(err)
	}
	second, err := prompt("password: ")
	if err != nil {
		t.Fatalf("second prompt lost buffered input: %v", err)
	}
	if first != "alice" || second != "bob" {
		t.Fatalf("first=%q second=%q", first, second)
	}
}
