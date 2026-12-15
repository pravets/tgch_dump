package tgclient

import (
	"context"
	"strings"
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
