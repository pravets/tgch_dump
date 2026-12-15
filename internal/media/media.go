package media

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/gotd/td/telegram/downloader"
	"github.com/gotd/td/telegram/query/messages"
	"github.com/gotd/td/tg"
)

const fileDateLayout = "2006-01-02_15-04-05"

type Info struct {
	FileID   int64
	Kind     string
	Name     string
	MIME     string
	Size     int64
	Location tg.InputFileLocationClass
}

// Extract returns all downloadable media attachments of a message: classic
// MessageMediaPhoto/Document plus rich-message photos and documents.
func Extract(msg *tg.Message) []Info {
	if msg == nil {
		return nil
	}
	var out []Info
	seen := map[int64]bool{}
	add := func(in Info, ok bool) {
		if !ok || in.FileID == 0 || seen[in.FileID] {
			return
		}
		seen[in.FileID] = true
		out = append(out, in)
	}
	if in, ok := classicInfo(msg); ok {
		add(in, true)
	}
	for _, pc := range msg.RichMessage.Photos {
		if pc == nil {
			continue
		}
		p, ok := pc.AsNotEmpty()
		if !ok || p == nil {
			continue
		}
		add(richPhotoInfo(p))
	}
	for _, dc := range msg.RichMessage.Documents {
		if dc == nil {
			continue
		}
		d, ok := dc.AsNotEmpty()
		if !ok || d == nil {
			continue
		}
		add(richDocumentInfo(d))
	}
	return out
}

func classicInfo(msg *tg.Message) (Info, bool) {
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
		size = photoSize(p)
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

type sizedPhoto interface {
	GetW() int
	GetH() int
	GetType() string
}

func photoSize(p *tg.Photo) int64 {
	var size int64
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
	return size
}

func richPhotoInfo(p *tg.Photo) (Info, bool) {
	if p == nil || p.ID == 0 {
		return Info{}, false
	}
	var thumbSize string
	var maxW, maxH int
	for _, g := range p.Sizes {
		if sz, ok := g.(sizedPhoto); ok && sz.GetW() > maxW && sz.GetH() > maxH {
			thumbSize = sz.GetType()
			maxW, maxH = sz.GetW(), sz.GetH()
		}
	}
	if thumbSize == "" {
		return Info{}, false
	}
	name := fmt.Sprintf("photo%d_%s.jpg", p.ID, time.Unix(int64(p.Date), 0).UTC().Format(fileDateLayout))
	return Info{
		FileID:   p.ID,
		Kind:     "photo",
		Name:     name,
		MIME:     "image/jpeg",
		Size:     photoSize(p),
		Location: p.AsInputPhotoFileLocation(thumbSize),
	}, true
}

func richDocumentInfo(d *tg.Document) (Info, bool) {
	if d == nil || d.ID == 0 {
		return Info{}, false
	}
	return Info{
		FileID:   d.ID,
		Kind:     "document",
		Name:     documentFilename(d),
		MIME:     d.MimeType,
		Size:     d.Size,
		Location: d.AsInputDocumentFileLocation(""),
	}, true
}

func documentFilename(d *tg.Document) string {
	var filename, ext string
	for _, attr := range d.Attributes {
		switch v := attr.(type) {
		case *tg.DocumentAttributeImageSize:
			switch d.MimeType {
			case "image/png":
				ext = ".png"
			case "image/webp":
				ext = ".webp"
			case "image/tiff":
				ext = ".tif"
			default:
				ext = ".jpg"
			}
		case *tg.DocumentAttributeAnimated:
			ext = ".gif"
		case *tg.DocumentAttributeSticker:
			ext = ".webp"
		case *tg.DocumentAttributeVideo:
			switch d.MimeType {
			case "video/mpeg":
				ext = ".mpeg"
			case "video/webm":
				ext = ".webm"
			case "video/ogg":
				ext = ".ogg"
			default:
				ext = ".mp4"
			}
		case *tg.DocumentAttributeAudio:
			switch d.MimeType {
			case "audio/webm":
				ext = ".webm"
			case "audio/aac":
				ext = ".aac"
			case "audio/ogg":
				ext = ".ogg"
			default:
				ext = ".mp3"
			}
		case *tg.DocumentAttributeFilename:
			filename = v.FileName
		}
	}
	if filename == "" {
		filename = fmt.Sprintf("doc%d_%s%s", d.ID, time.Unix(int64(d.Date), 0).UTC().Format(fileDateLayout), ext)
	}
	return filename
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
