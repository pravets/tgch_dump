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
	Location tg.InputFileLocationClass
}

func Extract(msg *tg.Message) (Info, bool) {
	if msg == nil {
		return Info{}, false
	}
	var id int64
	var kind string
	switch m := msg.Media.(type) {
	case *tg.MessageMediaPhoto:
		p, ok := m.Photo.AsNotEmpty()
		if !ok {
			return Info{}, false
		}
		id, kind = p.ID, "photo"
	case *tg.MessageMediaDocument:
		d, ok := m.Document.AsNotEmpty()
		if !ok {
			return Info{}, false
		}
		id, kind = d.ID, "document"
	default:
		return Info{}, false
	}
	f, ok := messages.Elem{Msg: msg}.File()
	if !ok {
		return Info{}, false
	}
	return Info{FileID: id, Kind: kind, Name: f.Name, MIME: f.MIMEType, Location: f.Location}, true
}

type Downloader interface {
	Download(ctx context.Context, loc tg.InputFileLocationClass, path string) error
}

func Save(ctx context.Context, d Downloader, channelDir string, postID int, info Info) (string, int64, error) {
	ext := filepath.Ext(info.Name)
	if ext == "" {
		ext = ".bin"
	}
	fname := strconv.FormatInt(info.FileID, 10) + ext
	dir := filepath.Join(channelDir, "media", strconv.Itoa(postID))
	full := filepath.Join(dir, fname)
	rel := "../media/" + strconv.Itoa(postID) + "/" + fname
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
	DL  *downloader.Downloader
	API *tg.Client
}

func (g GotdDownloader) Download(ctx context.Context, loc tg.InputFileLocationClass, path string) error {
	_, err := g.DL.Download(g.API, loc).ToPath(ctx, path)
	return err
}
