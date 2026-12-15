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
	"github.com/pravets/tgch_dump/internal/progress"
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
	Media   int
	Bytes   int64
}

type Fetcher struct {
	API       API
	Store     *store.Store
	Media     media.Downloader
	WithMedia bool
	Progress  *progress.Progress

	// RescanWindow is the number of trailing messages re-checked for edits
	// and deletes after a Sync pass; <= 0 means 100.
	RescanWindow int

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

// resultCount returns the server-reported total message count, or 0 when the
// response variant does not carry one (messages.messages has no count field).
func resultCount(res tg.MessagesMessagesClass) int {
	switch v := res.(type) {
	case *tg.MessagesChannelMessages:
		return v.Count
	case *tg.MessagesMessagesSlice:
		return v.Count
	}
	return 0
}

func rawMessageID(r tg.MessageClass) int {
	switch v := r.(type) {
	case *tg.Message:
		return v.ID
	case *tg.MessageService:
		return v.ID
	case *tg.MessageEmpty:
		return v.ID
	}
	return 0
}

func rawLastID(raw []tg.MessageClass) int {
	for i := len(raw) - 1; i >= 0; i-- {
		if id := rawMessageID(raw[i]); id > 0 {
			return id
		}
	}
	return 0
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
	watermark := st.LastMessageID
	initialMessages := st.Messages
	limited := limit > 0
	truncated := false
	saveState := func() error {
		if limited {
			// A limit-truncated pass must never persist a new watermark,
			// otherwise older history becomes unreachable. The processed
			// message count is also held back so a later full pass counts
			// those messages instead of double-counting them.
			st2 := st
			st2.LastMessageID = watermark
			st2.Messages = initialMessages
			return f.Store.SaveState(slug, st2)
		}
		return f.Store.SaveState(slug, st)
	}
	offsetID := 0
	got := 0
	var pending []*tg.Message

	started := false
	startProgress := func(resp tg.MessagesMessagesClass) {
		if started {
			return
		}
		started = true
		var total int64
		if limit > 0 {
			total = int64(limit)
			if count := int64(resultCount(resp)); count > 0 && count < total {
				total = count
			}
		} else if count := int64(resultCount(resp)); count > 0 {
			if watermark > 0 {
				total = count - int64(st.Messages)
			} else {
				total = count
			}
		}
		if total < 0 {
			total = 0
		}
		f.Progress.StartChannel(slug, total)
	}

	// flush processes a newest-first batch while keeping a trailing album run
	// that may continue on the next page. When force is true all messages are
	// processed.
	flush := func(batch []*tg.Message, force bool) ([]*tg.Message, error) {
		if len(batch) == 0 {
			return nil, nil
		}
		split := len(batch)
		if !force {
			if gid := groupedID(batch[len(batch)-1]); gid != 0 {
				i := len(batch) - 1
				for i > 0 && groupedID(batch[i-1]) == gid {
					i--
				}
				split = i
			}
		}
		if split > 0 {
			r, err := f.processUnit(ctx, slug, batch[:split], &st)
			if err != nil {
				return nil, err
			}
			res.Added += r.Added
			res.Updated += r.Updated
			res.Media += r.Media
			res.Bytes += r.Bytes
			f.Progress.SetCounters(int64(res.Added), int64(res.Updated), int64(res.Media), res.Bytes)
			for _, m := range batch[:split] {
				if m.ID > st.LastMessageID {
					st.LastMessageID = m.ID
				}
			}
		}
		if split < len(batch) {
			held := make([]*tg.Message, len(batch[split:]))
			copy(held, batch[split:])
			return held, nil
		}
		return nil, nil
	}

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
		startProgress(resp)
		raw := resultMessages(resp)
		if len(raw) == 0 {
			break
		}
		for _, r := range raw {
			if watermark > 0 && rawMessageID(r) <= watermark {
				break
			}
			f.Progress.AddMessages(1)
			st.Messages++
		}
		msgs := toMessages(raw)
		var fresh []*tg.Message
		reachWatermark := false
		for _, m := range msgs {
			if watermark > 0 && m.ID <= watermark {
				reachWatermark = true
				break
			}
			fresh = append(fresh, m)
		}
		if len(fresh) > 0 {
			batch := make([]*tg.Message, 0, len(pending)+len(fresh))
			batch = append(batch, pending...)
			batch = append(batch, fresh...)
			pending, err = flush(batch, false)
			if err != nil {
				return res, err
			}
		}
		// limit считает сообщения, а не посты
		got += len(raw)
		if watermark > 0 && reachWatermark {
			break
		}
		lastID := rawLastID(raw)
		if lastID <= 0 || lastID == offsetID {
			break
		}
		offsetID = lastID
		if limit > 0 && got >= limit {
			truncated = true
			break
		}
		if err := saveState(); err != nil {
			return res, err
		}
	}
	if len(pending) > 0 {
		if _, err := flush(pending, true); err != nil {
			return res, err
		}
	}
	if truncated {
		// Posts fetched by a limited pass are written idempotently, but the
		// watermark and message count stay put and the trailing rescan is
		// skipped so a later full pass can still reach all older history.
		st.LastMessageID = watermark
		st.Messages = initialMessages
		if err := f.Store.SaveState(slug, st); err != nil {
			return res, err
		}
		f.Progress.FinishChannel(fmt.Sprintf("added=%d updated=%d deleted=%d", res.Added, res.Updated, res.Deleted))
		return res, nil
	}
	st.LastScanUnix = time.Now().Unix()
	if err := f.Store.SaveState(slug, st); err != nil {
		return res, err
	}
	window := f.RescanWindow
	if window <= 0 {
		window = 100
	}
	rr, err := f.Rescan(ctx, slug, ip, window)
	if err != nil {
		return res, err
	}
	res.Added += rr.Added
	res.Updated += rr.Updated
	res.Deleted += rr.Deleted
	res.Media += rr.Media
	res.Bytes += rr.Bytes
	// new messages counted as Added, but edits pulled by rescan are Updated
	f.Progress.SetCounters(int64(res.Added), int64(res.Updated), int64(res.Media), res.Bytes)
	f.Progress.FinishChannel(fmt.Sprintf("added=%d updated=%d deleted=%d", res.Added, res.Updated, res.Deleted))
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
	rawMsgs := resultMessages(resp)
	if len(rawMsgs) == 0 {
		// Empty history response (server glitch, empty channel, transient
		// error): do not sweep — otherwise every known post would be
		// marked deleted.
		f.Progress.EventFor(slug, fmt.Sprintf("rescan: updated=%d deleted=%d", res.Updated, res.Deleted))
		return res, nil
	}
	msgs := toMessages(rawMsgs)
	units := unitsOf(msgs)
	seen := map[int]bool{}
	for _, u := range units {
		// альбом целиком (даже если в окне оказался один его элемент):
		// неполный альбом пропускаем и помечаем все его id как увиденные,
		// чтобы sweep удаления его не тронул; у полного альбома виден только
		// u.id, чтобы устаревшие фрагменты под id членов альбома вычищались
		isAlbum := false
		for _, m := range u.msgs {
			if groupedID(m) != 0 {
				isAlbum = true
				break
			}
		}
		if isAlbum {
			ids, complete := f.albumIDs(ctx, ip, u)
			if !complete {
				for _, id := range ids {
					seen[id] = true
				}
				continue
			}
		}
		seen[u.id] = true
		raw, err := encodeUnit(u.msgs)
		if err != nil {
			return res, err
		}
		sum := hash(raw)
		if st.Hashes[fmt.Sprint(u.id)] == sum {
			// Content matches; only re-process a post previously marked
			// deleted when the server has it again (revival).
			p, _, rerr := f.Store.ReadPost(slug, u.id)
			if rerr != nil || !p.Deleted {
				continue
			}
		}
		r, err := f.processUnit(ctx, slug, u.msgs, &st)
		if err != nil {
			return res, err
		}
		res.Added += r.Added
		res.Updated += r.Updated
		res.Media += r.Media
		res.Bytes += r.Bytes
	}
	// исчезнувшие посты в окне => deleted
	oldest := rawLastID(rawMsgs)
	complete := len(rawMsgs) < window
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
	f.Progress.EventFor(slug, fmt.Sprintf("rescan: updated=%d deleted=%d", res.Updated, res.Deleted))
	return res, nil
}

// albumIDs fetches the history around an album unit and returns every message
// ID sharing its GroupedID plus whether the unit already contains the complete
// album.
func (f *Fetcher) albumIDs(ctx context.Context, ip tg.InputPeerClass, u postUnit) ([]int, bool) {
	gid := groupedID(u.msgs[0])
	seen := map[int]bool{}
	var ids []int
	for _, m := range u.msgs {
		if !seen[m.ID] {
			seen[m.ID] = true
			ids = append(ids, m.ID)
		}
	}
	resp, err := f.getHistory(ctx, &tg.MessagesGetHistoryRequest{
		Peer:     ip,
		OffsetID: u.id + 11,
		Limit:    15,
	}, nil)
	if err != nil {
		return ids, false
	}
	for _, m := range toMessages(resultMessages(resp)) {
		if groupedID(m) == gid && !seen[m.ID] {
			seen[m.ID] = true
			ids = append(ids, m.ID)
		}
	}
	return ids, len(ids) == len(u.msgs)
}

func (f *Fetcher) processUnit(ctx context.Context, slug string, msgs []*tg.Message, st *store.State) (SyncResult, error) {
	var res SyncResult
	units := unitsOf(msgs)
	for _, u := range units {
		existed := f.Store.Exists(slug, u.id)
		mediaFiles := map[int64]render.MediaFile{}
		var mediaMeta []model.Media
		if f.WithMedia && f.Media != nil {
			dl := f.Media
			if f.Progress != nil {
				if pd, ok := f.Media.(media.ProgressDownloader); ok {
					dl = pd.WithProgress(func(done, total int64) {
						f.Progress.FileProgress(done)
					})
				}
			}
			for _, m := range u.msgs {
				info, ok := media.Extract(m)
				if !ok {
					continue
				}
				cached := false
				if _, _, ok := media.Lookup(f.Store.ChannelDir(slug), u.id, info); ok {
					cached = true
				}
				if !cached {
					f.Progress.FileStart(info.Name, info.Size)
				}
				rel, size, err := media.Save(ctx, dl, f.Store.ChannelDir(slug), u.id, info)
				if !cached {
					f.Progress.FileDone()
				}
				if err != nil {
					return res, fmt.Errorf("download media %d: %w", info.FileID, err)
				}
				mediaFiles[int64(m.ID)] = render.MediaFile{FileID: info.FileID, Kind: info.Kind, Rel: rel, MIME: info.MIME, Size: size}
				mediaMeta = append(mediaMeta, model.Media{FileID: info.FileID, Type: info.Kind, File: rel2store(rel), MIME: info.MIME, Size: size})
				if !cached {
					res.Media++
					res.Bytes += size
				}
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
