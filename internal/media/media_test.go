package media

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/gotd/td/tg"
)

type fakeDL struct{ calls int }

func (f *fakeDL) Download(ctx context.Context, loc tg.InputFileLocationClass, path string) error {
	f.calls++
	return os.WriteFile(path, []byte("data"), 0o644)
}

// failingRenameDL writes the .part file and then occupies the destination path
// with a directory so os.Rename fails.
type failingRenameDL struct{ dest string }

func (d *failingRenameDL) Download(ctx context.Context, loc tg.InputFileLocationClass, path string) error {
	if err := os.WriteFile(path, []byte("data"), 0o644); err != nil {
		return err
	}
	return os.MkdirAll(d.dest, 0o755)
}

func TestSaveIdempotent(t *testing.T) {
	dir := t.TempDir()
	dl := &fakeDL{}
	info := Info{FileID: 123, Kind: "photo", Name: "photo123.jpg", MIME: "image/jpeg"}
	rel, _, err := Save(context.Background(), dl, dir, 10, info)
	if err != nil {
		t.Fatal(err)
	}
	if rel != "../media/10/123.jpg" {
		t.Fatalf("rel = %q", rel)
	}
	if dl.calls != 1 {
		t.Fatalf("calls = %d", dl.calls)
	}
	if _, _, err := Save(context.Background(), dl, dir, 10, info); err != nil {
		t.Fatal(err)
	}
	if dl.calls != 1 {
		t.Fatalf("second save must not re-download, calls = %d", dl.calls)
	}
	if _, err := os.Stat(filepath.Join(dir, "media/10/123.jpg")); err != nil {
		t.Fatal(err)
	}
}

func TestSaveRenameFailureCleansUpPartFile(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "media", "10", "123.jpg")
	dl := &failingRenameDL{dest: dest}
	info := Info{FileID: 123, Kind: "photo", Name: "photo123.jpg", MIME: "image/jpeg"}

	if _, _, err := Save(context.Background(), dl, dir, 10, info); err == nil {
		t.Fatal("expected rename error")
	}
	if _, err := os.Stat(dest + ".part"); !os.IsNotExist(err) {
		t.Fatalf(".part file left behind after rename failure: %v", err)
	}
}
