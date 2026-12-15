package media

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/gotd/td/telegram/downloader"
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

type fakeDownloadBuilder struct {
	withProgressCalls int
	progress          downloader.ProgressFunc
	path              string
}

func (f *fakeDownloadBuilder) WithProgress(p downloader.ProgressFunc) downloadBuilder {
	f.withProgressCalls++
	f.progress = p
	return f
}

func (f *fakeDownloadBuilder) ToPath(ctx context.Context, path string) (tg.StorageFileTypeClass, error) {
	f.path = path
	if f.progress != nil {
		f.progress(10, 100)
		f.progress(100, 100)
	}
	return nil, nil
}

func TestGotdDownloaderOnProgressWiring(t *testing.T) {
	old := newDownloadBuilder
	defer func() { newDownloadBuilder = old }()

	fb := &fakeDownloadBuilder{}
	newDownloadBuilder = func(*downloader.Downloader, *tg.Client, tg.InputFileLocationClass) downloadBuilder {
		return fb
	}

	var calls [][2]int64
	g := GotdDownloader{OnProgress: func(done, total int64) {
		calls = append(calls, [2]int64{done, total})
	}}
	if err := g.Download(context.Background(), nil, "/tmp/x"); err != nil {
		t.Fatal(err)
	}
	if fb.withProgressCalls != 1 {
		t.Fatalf("WithProgress calls = %d, want 1", fb.withProgressCalls)
	}
	if len(calls) != 2 || calls[0] != [2]int64{10, 100} || calls[1] != [2]int64{100, 100} {
		t.Fatalf("progress calls = %v", calls)
	}
	if fb.path != "/tmp/x" {
		t.Fatalf("path = %q", fb.path)
	}

	// Without OnProgress the builder must not receive a progress callback.
	fb2 := &fakeDownloadBuilder{}
	newDownloadBuilder = func(*downloader.Downloader, *tg.Client, tg.InputFileLocationClass) downloadBuilder {
		return fb2
	}
	if err := (GotdDownloader{}).Download(context.Background(), nil, "/tmp/y"); err != nil {
		t.Fatal(err)
	}
	if fb2.withProgressCalls != 0 {
		t.Fatalf("WithProgress called with nil OnProgress")
	}
}

func TestGotdDownloaderWithProgress(t *testing.T) {
	g := GotdDownloader{}
	fn := func(done, total int64) {}
	g2, ok := g.WithProgress(fn).(GotdDownloader)
	if !ok {
		t.Fatal("WithProgress did not return GotdDownloader")
	}
	if g2.OnProgress == nil || g.OnProgress != nil {
		t.Fatalf("WithProgress mutated original or missed callback")
	}
}

func TestExtractNilMediaDoesNotPanic(t *testing.T) {
	cases := []*tg.Message{
		{ID: 1, Media: &tg.MessageMediaPhoto{}},
		{ID: 2, Media: &tg.MessageMediaDocument{}},
		{ID: 3, Media: nil},
		{ID: 4, Media: (*tg.MessageMediaPhoto)(nil)},
		{ID: 5, Media: (*tg.MessageMediaDocument)(nil)},
	}
	for _, m := range cases {
		info, ok := Extract(m)
		if ok || info != (Info{}) {
			t.Fatalf("msg %d: got %+v ok=%v, want zero/false", m.ID, info, ok)
		}
	}
	if _, ok := Extract(nil); ok {
		t.Fatal("nil message must return false")
	}
}

func TestExtractSize(t *testing.T) {
	doc := &tg.Document{ID: 10, MimeType: "application/octet-stream", Size: 1234, Date: 1, AccessHash: 2}
	info, ok := Extract(&tg.Message{ID: 1, Media: &tg.MessageMediaDocument{Document: doc}})
	if !ok || info.Size != 1234 {
		t.Fatalf("document extract = %+v, ok=%v", info, ok)
	}

	photo := &tg.Photo{ID: 20, Date: 1, Sizes: []tg.PhotoSizeClass{
		&tg.PhotoSize{Type: "s", W: 100, H: 100, Size: 500},
		&tg.PhotoSize{Type: "m", W: 200, H: 200, Size: 1500},
	}}
	info, ok = Extract(&tg.Message{ID: 2, Media: &tg.MessageMediaPhoto{Photo: photo}})
	if !ok || info.Size != 1500 {
		t.Fatalf("photo extract = %+v, ok=%v", info, ok)
	}
}
