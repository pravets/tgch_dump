package fetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"github.com/pravets/tgch_dump/internal/media"
	"github.com/pravets/tgch_dump/internal/model"
	"github.com/pravets/tgch_dump/internal/render"
	"github.com/pravets/tgch_dump/internal/store"
	"github.com/pravets/tgch_dump/internal/tljson"
)

type API interface {
	MessagesGetHistory(ctx context.Context, req *tg.MessagesGetHistoryRequest) (tg.MessagesMessagesClass, error)
}

type SyncResult struct {
	Added   int
	Updated int
	Deleted int
}

type Fetcher struct {
	API       API
	Store     *store.Store
	Media     media.Downloader
	WithMedia bool

	// sleep is used to wait out FLOOD_WAIT; tests may override it.
	sleep func(ctx context.Context, d time.Duration) error
}

type postUnit struct {
	msgs []*tg.Message
	id   int // id первого сообщения
}

func unitsOf(msgs []*tg.Message) []postUnit {
	var units []postUnit
	for _, g := range Group(msgs) {
		if len(g) == 0 {
			continue
		}
		minID := g[0].ID
		for _, m := range g {
			if m.ID < minID {
				minID = m.ID
			}
		}
		units = append(units, postUnit{msgs: g, id: minID})
	}
	return units
}

func toMessages(raw []tg.MessageClass) []*tg.Message {
	var out []*tg.Message
	for _, r := range raw {
		m, ok := r.(*tg.Message)
		if !ok || m.ID == 0 {
			continue // MessageService/MessageEmpty — не посты
		}
		out = append(out, m)
	}
	return out
}

func resultMessages(res tg.MessagesMessagesClass) []tg.MessageClass {
	switch v := res.(type) {
	case *tg.MessagesMessages:
		return v.Messages
	case *tg.MessagesMessagesSlice:
		return v.Messages
	case *tg.MessagesChannelMessages:
		return v.Messages
	}
	return nil
}

func (f *Fetcher) sleepWait(ctx context.Context, d time.Duration) error {
	if f.sleep != nil {
		return f.sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// getHistory calls MessagesGetHistory, waiting out FLOOD_WAIT and retrying.
// beforeSleep (if non-nil) runs before each wait, allowing the caller to
// persist state so progress is not lost during a long flood wait.
func (f *Fetcher) getHistory(ctx context.Context, req *tg.MessagesGetHistoryRequest, beforeSleep func() error) (tg.MessagesMessagesClass, error) {
	for {
		resp, err := f.API.MessagesGetHistory(ctx, req)
		if err == nil {
			return resp, nil
		}
		wait, ok := tgerr.AsFloodWait(err)
		if !ok {
			return nil, err
		}
		if beforeSleep != nil {
			if err := beforeSleep(); err != nil {
				return nil, err
			}
		}
		if err := f.sleepWait(ctx, wait); err != nil {
			return nil, err
		}
	}
}

// Sync does a full pass when there is no watermark, otherwise fetches only
// messages with ID > state.LastMessageID. It also rescans the trailing window
// to catch edits/deletes missed while offline.
func (f *Fetcher) Sync(ctx context.Context, slug string, ip tg.InputPeerClass, limit int) (SyncResult, error) {
	var res SyncResult
	st, err := f.Store.LoadState(slug)
	if err != nil {
		return res, err
	}
	saveState := func() error { return f.Store.SaveState(slug, st) }
	offsetID := 0
	got := 0
	maxNewID := st.LastMessageID
	for {
		pageSize := 100
		if limit > 0 && limit-got < pageSize {
			pageSize = limit - got
		}
		if pageSize <= 0 {
			break
		}
		resp, err := f.getHistory(ctx, &tg.MessagesGetHistoryRequest{
			Peer:     ip,
			OffsetID: offsetID,
			Limit:    pageSize,
		}, saveState)
		if err != nil {
			return res, fmt.Errorf("get history offset %d: %w", offsetID, err)
		}
		msgs := toMessages(resultMessages(resp))
		if len(msgs) == 0 {
			break
		}
		var fresh []*tg.Message
		reachWatermark := false
		for _, m := range msgs {
			if st.LastMessageID > 0 && m.ID <= st.LastMessageID {
				reachWatermark = true
				break
			}
			fresh = append(fresh, m)
		}
		if len(fresh) > 0 {
			r, err := f.processUnit(ctx, slug, fresh, &st)
			if err != nil {
				return res, err
			}
			res.Added += r.Added
			res.Updated += r.Updated
			if first := fresh[0].ID; first > maxNewID {
				maxNewID = first
			}
		}
		// limit считает сообщения, а не посты
		got += len(msgs)
		if st.LastMessageID > 0 && reachWatermark {
			break
		}
		lastID := msgs[len(msgs)-1].ID
		if lastID <= 0 || lastID == offsetID {
			break
		}
		offsetID = lastID
		if limit > 0 && got >= limit {
			break
		}
		if err := f.Store.SaveState(slug, st); err != nil {
			return res, err
		}
	}
	if maxNewID > st.LastMessageID {
		st.LastMessageID = maxNewID
	}
	st.LastScanUnix = time.Now().Unix()
	if err := f.Store.SaveState(slug, st); err != nil {
		return res, err
	}
	rr, err := f.Rescan(ctx, slug, ip, 100)
	if err != nil {
		return res, err
	}
	res.Added += rr.Added
	res.Updated += rr.Updated
	res.Deleted += rr.Deleted
	// new messages counted as Added, but edits pulled by rescan are Updated
	return res, nil
}

// Rescan re-fetches the last `window` messages and compares content hashes:
// changed posts are rewritten, posts absent from the server are marked deleted.
func (f *Fetcher) Rescan(ctx context.Context, slug string, ip tg.InputPeerClass, window int) (SyncResult, error) {
	var res SyncResult
	st, err := f.Store.LoadState(slug)
	if err != nil {
		return res, err
	}
	if window <= 0 {
		window = 100
	}
	saveState := func() error { return f.Store.SaveState(slug, st) }
	resp, err := f.getHistory(ctx, &tg.MessagesGetHistoryRequest{
		Peer:  ip,
		Limit: window,
	}, saveState)
	if err != nil {
		return res, fmt.Errorf("rescan history: %w", err)
	}
	msgs := toMessages(resultMessages(resp))
	units := unitsOf(msgs)
	seen := map[int]bool{}
	for _, u := range units {
		// альбом целиком: если в окно попал не весь альбом, пропускаем
		if len(u.msgs) > 1 && !f.fullAlbum(ctx, ip, u) {
			seen[u.id] = true
			continue
		}
		seen[u.id] = true
		raw, err := encodeUnit(u.msgs)
		if err != nil {
			return res, err
		}
		sum := hash(raw)
		if st.Hashes[fmt.Sprint(u.id)] == sum {
			continue
		}
		r, err := f.processUnit(ctx, slug, u.msgs, &st)
		if err != nil {
			return res, err
		}
		res.Added += r.Added
		res.Updated += r.Updated
	}
	// исчезнувшие посты в окне => deleted
	oldest := 0
	if len(msgs) > 0 {
		oldest = msgs[len(msgs)-1].ID
	}
	complete := len(msgs) < window
	for idStr := range st.Hashes {
		var id int
		if _, err := fmt.Sscan(idStr, &id); err != nil {
			continue
		}
		if seen[id] {
			continue
		}
		// если окно не полное, посты старше самого старого в окне не трогаем;
		// если выборка полная, отсутствующий пост считается удалённым
		if !complete && oldest > 0 && id < oldest {
			continue
		}
		if st.LastMessageID >= id && f.Store.Exists(slug, id) {
			p, _, err := f.Store.ReadPost(slug, id)
			if err != nil || p.Deleted {
				continue
			}
			if err := f.Store.MarkDeleted(slug, id); err != nil {
				return res, err
			}
			res.Deleted++
		}
	}
	if err := f.Store.SaveState(slug, st); err != nil {
		return res, err
	}
	return res, nil
}

func (f *Fetcher) fullAlbum(ctx context.Context, ip tg.InputPeerClass, u postUnit) bool {
	resp, err := f.getHistory(ctx, &tg.MessagesGetHistoryRequest{
		Peer:     ip,
		OffsetID: u.id + 11,
		Limit:    15,
	}, nil)
	if err != nil {
		return false
	}
	msgs := toMessages(resultMessages(resp))
	gid := groupedID(u.msgs[0])
	n := 0
	for _, m := range msgs {
		if groupedID(m) == gid {
			n++
		}
	}
	return n >= len(u.msgs)
}

func (f *Fetcher) processUnit(ctx context.Context, slug string, msgs []*tg.Message, st *store.State) (SyncResult, error) {
	var res SyncResult
	units := unitsOf(msgs)
	for _, u := range units {
		existed := f.Store.Exists(slug, u.id)
		mediaFiles := map[int64]render.MediaFile{}
		var mediaMeta []model.Media
		if f.WithMedia && f.Media != nil {
			for _, m := range u.msgs {
				info, ok := media.Extract(m)
				if !ok {
					continue
				}
				rel, size, err := media.Save(ctx, f.Media, f.Store.ChannelDir(slug), u.id, info)
				if err != nil {
					return res, fmt.Errorf("download media %d: %w", info.FileID, err)
				}
				mediaFiles[int64(m.ID)] = render.MediaFile{FileID: info.FileID, Kind: info.Kind, Rel: rel, MIME: info.MIME, Size: size}
				mediaMeta = append(mediaMeta, model.Media{FileID: info.FileID, Type: info.Kind, File: rel2store(rel), MIME: info.MIME, Size: size})
			}
		}
		ref := func(kind string, id int64) (string, bool) {
			for _, mf := range mediaFiles {
				if mf.FileID == id {
					return mf.Rel, true
				}
			}
			return "", false
		}
		p := render.BuildPost(slug, u.msgs, mediaFiles, ref)
		if len(mediaMeta) > 0 && len(p.Media) == 0 {
			p.Media = mediaMeta
		}
		raw, err := encodeUnit(u.msgs)
		if err != nil {
			return res, err
		}
		if err := f.Store.WritePost(slug, p, raw); err != nil {
			return res, err
		}
		if st.Hashes == nil {
			st.Hashes = map[string]string{}
		}
		st.Hashes[fmt.Sprint(u.id)] = hash(raw)
		if existed {
			res.Updated++
		} else {
			res.Added++
		}
	}
	return res, nil
}

func rel2store(rel string) string {
	if len(rel) > 3 && strings.HasPrefix(rel, "../") {
		return rel[3:]
	}
	return rel
}

func hash(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func encodeUnit(msgs []*tg.Message) ([]byte, error) {
	arr := make([]any, 0, len(msgs))
	for _, m := range msgs {
		arr = append(arr, m)
	}
	data, err := tljson.Marshal(arr)
	if err != nil {
		return nil, err
	}
	// tljson.Marshal сериализует срез как JSON-массив
	return data, nil
}
