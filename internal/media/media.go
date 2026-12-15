package media

import (
	"context"
	"os"
	"path/filepath"
	"strconv"

	"github.com/gotd/td/telegram/downloader"
	"github.com/gotd/td/telegram/query/messages"
	"github.com/gotd/td/tg"
)

type Info struct {
	FileID   int64
	Kind     string
	Name     string
	MIME     string
	Size     int64
	Location tg.InputFileLocationClass
}

func Extract(msg *tg.Message) (Info, bool) {
	if msg == nil {
		return Info{}, false
	}
	var id, size int64
	var kind string
	switch m := msg.Media.(type) {
	case *tg.MessageMediaPhoto:
		if m == nil || m.Photo == nil {
			return Info{}, false
		}
		p, ok := m.Photo.AsNotEmpty()
		if !ok {
			return Info{}, false
		}
		id, kind = p.ID, "photo"
		for _, s := range p.Sizes {
			switch v := s.(type) {
			case *tg.PhotoSize:
				if int64(v.Size) > size {
					size = int64(v.Size)
				}
			case *tg.PhotoSizeProgressive:
				if n := len(v.Sizes); n > 0 && int64(v.Sizes[n-1]) > size {
					size = int64(v.Sizes[n-1])
				}
			}
		}
	case *tg.MessageMediaDocument:
		if m == nil || m.Document == nil {
			return Info{}, false
		}
		d, ok := m.Document.AsNotEmpty()
		if !ok {
			return Info{}, false
		}
		id, kind, size = d.ID, "document", d.Size
	default:
		return Info{}, false
	}
	f, ok := messages.Elem{Msg: msg}.File()
	if !ok {
		return Info{}, false
	}
	return Info{FileID: id, Kind: kind, Name: f.Name, MIME: f.MIMEType, Size: size, Location: f.Location}, true
}

type Downloader interface {
	Download(ctx context.Context, loc tg.InputFileLocationClass, path string) error
}

// ProgressDownloader is optionally implemented by a Downloader that can report
// per-file byte progress.
type ProgressDownloader interface {
	WithProgress(fn func(done, total int64)) Downloader
}

func mediaPath(channelDir string, postID int, info Info) (full, rel, dir, fname string) {
	ext := filepath.Ext(info.Name)
	if ext == "" {
		ext = ".bin"
	}
	fname = strconv.FormatInt(info.FileID, 10) + ext
	dir = filepath.Join(channelDir, "media", strconv.Itoa(postID))
	full = filepath.Join(dir, fname)
	rel = "../media/" + strconv.Itoa(postID) + "/" + fname
	return full, rel, dir, fname
}

// Lookup reports whether the media file already exists on disk (non-empty)
// without downloading it. It returns the relative path and stored size.
func Lookup(channelDir string, postID int, info Info) (rel string, size int64, ok bool) {
	full, rel, _, _ := mediaPath(channelDir, postID, info)
	st, err := os.Stat(full)
	if err != nil || st.Size() <= 0 {
		return "", 0, false
	}
	return rel, st.Size(), true
}

func Save(ctx context.Context, d Downloader, channelDir string, postID int, info Info) (string, int64, error) {
	full, rel, dir, _ := mediaPath(channelDir, postID, info)
	if st, err := os.Stat(full); err == nil && st.Size() > 0 {
		return rel, st.Size(), nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", 0, err
	}
	tmp := full + ".part"
	if err := d.Download(ctx, info.Location, tmp); err != nil {
		os.Remove(tmp)
		return "", 0, err
	}
	if err := os.Rename(tmp, full); err != nil {
		os.Remove(tmp)
		return "", 0, err
	}
	st, err := os.Stat(full)
	if err != nil {
		return "", 0, err
	}
	return rel, st.Size(), nil
}

// GotdDownloader адаптер к telegram/downloader.
type GotdDownloader struct {
	DL         *downloader.Downloader
	API        *tg.Client
	OnProgress func(done, total int64)
}

// WithProgress returns a copy of the downloader that reports byte progress.
func (g GotdDownloader) WithProgress(fn func(done, total int64)) Downloader {
	g.OnProgress = fn
	return g
}

type downloadBuilder interface {
	WithProgress(downloader.ProgressFunc) downloadBuilder
	ToPath(ctx context.Context, path string) (tg.StorageFileTypeClass, error)
}

type gotdDownloadBuilder struct {
	b *downloader.Builder
}

func (g *gotdDownloadBuilder) WithProgress(p downloader.ProgressFunc) downloadBuilder {
	g.b = g.b.WithProgress(p)
	return g
}

func (g *gotdDownloadBuilder) ToPath(ctx context.Context, path string) (tg.StorageFileTypeClass, error) {
	return g.b.ToPath(ctx, path)
}

// newDownloadBuilder is a seam for tests; production uses the gotd builder.
var newDownloadBuilder = func(dl *downloader.Downloader, api *tg.Client, loc tg.InputFileLocationClass) downloadBuilder {
	return &gotdDownloadBuilder{b: dl.Download(api, loc)}
}

func (g GotdDownloader) Download(ctx context.Context, loc tg.InputFileLocationClass, path string) error {
	b := newDownloadBuilder(g.DL, g.API, loc)
	if g.OnProgress != nil {
		b = b.WithProgress(g.OnProgress)
	}
	_, err := b.ToPath(ctx, path)
	return err
}
