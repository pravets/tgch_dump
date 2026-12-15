package fetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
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
	truncated := false
	saveState := func() error {
		// Intermediate checkpoints during the history walk must keep the
		// ORIGINAL watermark and message count: a crash or error mid-pass
		// would otherwise persist advanced IDs and next Sync would never
		// fetch older history. The final checkpoint below persists the
		// advanced watermark once the pass has completed (or holds it back
		// entirely for a limit-truncated pass).
		st2 := st
		st2.LastMessageID = watermark
		st2.Messages = initialMessages
		return f.Store.SaveState(slug, st2)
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
// The window is paginated across multiple getHistory calls so windows larger
// than the server page size (~100) are fully covered instead of appearing
// complete after a single short page.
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
	var rawMsgs []tg.MessageClass
	historyComplete := false
	offsetID := 0
	for len(rawMsgs) < window {
		pageSize := window - len(rawMsgs)
		if pageSize > 100 {
			pageSize = 100
		}
		resp, err := f.getHistory(ctx, &tg.MessagesGetHistoryRequest{
			Peer:     ip,
			OffsetID: offsetID,
			Limit:    pageSize,
		}, saveState)
		if err != nil {
			return res, fmt.Errorf("rescan history: %w", err)
		}
		page := resultMessages(resp)
		if len(page) == 0 {
			historyComplete = true
			break
		}
		rawMsgs = append(rawMsgs, page...)
		lastID := rawLastID(page)
		if lastID <= 0 || lastID == offsetID {
			// Cannot advance further: treat as end of history.
			historyComplete = true
			break
		}
		offsetID = lastID
		// A short page is NOT a signal that history ended (the server may
		// cap pages below the requested size); keep paginating until the
		// window is filled or an empty/stuck page is seen.
	}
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
			full, complete := f.albumMsgs(ctx, ip, u)
			if !complete {
				for _, m := range full {
					seen[m.ID] = true
				}
				continue
			}
			if len(full) > len(u.msgs) {
				// Complete album recovered from surrounding history: rebuild
				// the canonical unit from all its members.
				u.msgs = full
				u.id = full[0].ID
				for _, m := range full {
					if m.ID < u.id {
						u.id = m.ID
					}
				}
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
			// deleted when the server has it again (revival), or one whose
			// media is missing while media downloads are enabled.
			p, _, rerr := f.Store.ReadPost(slug, u.id)
			if rerr != nil || !p.Deleted {
				if !f.WithMedia || f.mediaReady(slug, u) {
					continue
				}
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
	complete := historyComplete && len(rawMsgs) < window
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

// albumMsgs fetches history older than an album unit and returns all messages
// sharing its GroupedID (including the unit's own messages) plus whether the
// full album was observed. completeness is signalled by hitting a message with
// a different GroupedID (album boundary) or the end of history; an error is
// treated as incomplete so a partial album is never rewritten under a member ID.
func (f *Fetcher) albumMsgs(ctx context.Context, ip tg.InputPeerClass, u postUnit) ([]*tg.Message, bool) {
	if len(u.msgs) == 0 {
		return nil, false
	}
	gid := groupedID(u.msgs[0])
	seen := map[int]bool{}
	var msgs []*tg.Message
	maxID := 0
	for _, m := range u.msgs {
		if !seen[m.ID] {
			seen[m.ID] = true
			msgs = append(msgs, m)
		}
		if m.ID > maxID {
			maxID = m.ID
		}
	}
	const limit = 20
	resp, err := f.getHistory(ctx, &tg.MessagesGetHistoryRequest{
		Peer:     ip,
		OffsetID: maxID + 1,
		Limit:    limit,
	}, nil)
	if err != nil {
		return msgs, false
	}
	fetched := toMessages(resultMessages(resp))
	complete := len(fetched) < limit
	for _, m := range fetched {
		if groupedID(m) == gid {
			if !seen[m.ID] {
				seen[m.ID] = true
				msgs = append(msgs, m)
			}
			continue
		}
		// Albums are contiguous; a different grouped ID after the album run
		// marks the older boundary, so the whole album has been seen.
		complete = true
		break
	}
	sort.Slice(msgs, func(i, j int) bool { return msgs[i].ID < msgs[j].ID })
	return msgs, complete
}

func (f *Fetcher) processUnit(ctx context.Context, slug string, msgs []*tg.Message, st *store.State) (SyncResult, error) {
	var res SyncResult
	units := unitsOf(msgs)
	for _, u := range units {
		existed := f.Store.Exists(slug, u.id)
		oldPost, haveOld := f.previousPost(slug, u)
		mediaFiles := map[int64][]render.MediaFile{}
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
			dir := f.Store.ChannelDir(slug)
			for _, m := range u.msgs {
				for _, info := range media.Extract(m) {
					var rel string
					var size int64
					cached := false
					if r, sz, ok := media.Lookup(dir, u.id, info); ok {
						rel, size, cached = r, sz, true
					} else if haveOld {
						if r, sz, ok := oldMediaFile(dir, oldPost, info.FileID); ok {
							rel, size, cached = r, sz, true
						}
					}
					if !cached {
						f.Progress.FileStart(info.Name, info.Size)
						var err error
						rel, size, err = media.Save(ctx, dl, dir, u.id, info)
						f.Progress.FileDone()
						if err != nil {
							return res, fmt.Errorf("download media %d: %w", info.FileID, err)
						}
					}
					mf := render.MediaFile{FileID: info.FileID, Kind: info.Kind, Rel: rel, MIME: info.MIME, Size: size}
					mediaFiles[int64(m.ID)] = append(mediaFiles[int64(m.ID)], mf)
					mediaMeta = append(mediaMeta, model.Media{FileID: info.FileID, Type: info.Kind, File: rel2store(rel), MIME: info.MIME, Size: size})
					if !cached {
						res.Media++
						res.Bytes += size
					}
				}
			}
		} else if !f.WithMedia && haveOld && len(oldPost.Media) > 0 {
			// --media=false rewrite: carry over the media references and body
			// links from the stored post so previously downloaded files don't
			// become orphaned and the markdown keeps its media links.
			msgFileIDs := map[int64]int{}
			for _, m := range u.msgs {
				for _, info := range media.Extract(m) {
					if _, dup := msgFileIDs[info.FileID]; !dup {
						msgFileIDs[info.FileID] = m.ID
					}
				}
			}
			for _, om := range oldPost.Media {
				rel := om.File
				if !strings.HasPrefix(rel, "../") {
					rel = "../" + strings.TrimPrefix(rel, "../")
				}
				key, ok := msgFileIDs[om.FileID]
				if !ok && len(u.msgs) > 0 {
					key = u.msgs[0].ID
				}
				mediaFiles[int64(key)] = append(mediaFiles[int64(key)], render.MediaFile{FileID: om.FileID, Kind: om.Type, Rel: rel, MIME: om.MIME, Size: om.Size})
			}
			mediaMeta = append(mediaMeta, oldPost.Media...)
		}
		ref := func(kind string, id int64) (string, bool) {
			for _, files := range mediaFiles {
				for _, mf := range files {
					if mf.FileID == id {
						return mf.Rel, true
					}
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

// mediaReady reports whether every media file referenced by the unit's
// messages (and by the stored post frontmatter) already exists locally.
func (f *Fetcher) mediaReady(slug string, u postUnit) bool {
	dir := f.Store.ChannelDir(slug)
	for _, m := range u.msgs {
		for _, info := range media.Extract(m) {
			if _, _, ok := media.Lookup(dir, u.id, info); !ok {
				return false
			}
		}
	}
	if p, _, err := f.Store.ReadPost(slug, u.id); err == nil {
		for _, mm := range p.Media {
			path := filepath.Join(dir, strings.TrimPrefix(mm.File, "../"))
			st, err := os.Stat(path)
			if err != nil || st.Size() <= 0 {
				return false
			}
		}
	}
	return true
}

func rel2store(rel string) string {
	if len(rel) > 3 && strings.HasPrefix(rel, "../") {
		return rel[3:]
	}
	return rel
}

// previousPost returns the stored post this unit should inherit from. Besides
// the post at the canonical ID it checks the post owning any album member ID,
// covering canonical ID shifts after the first album member is deleted.
func (f *Fetcher) previousPost(slug string, u postUnit) (model.Post, bool) {
	if f.Store.Exists(slug, u.id) {
		if p, _, err := f.Store.ReadPost(slug, u.id); err == nil {
			return p, true
		}
	}
	for _, m := range u.msgs {
		if m.ID == u.id {
			continue
		}
		p, ok := findOwningPostIn(f.Store, slug, m.ID)
		if !ok || p.ID == u.id || p.Deleted {
			continue
		}
		return p, true
	}
	return model.Post{}, false
}

// oldMediaFile returns the existing on-disk media path from a previous post,
// allowing a canonical shift to re-link media stored under the old post ID
// instead of re-downloading or orphaning it.
func oldMediaFile(channelDir string, oldPost model.Post, fileID int64) (string, int64, bool) {
	for _, mm := range oldPost.Media {
		if mm.FileID != fileID {
			continue
		}
		rel := strings.TrimPrefix(mm.File, "../")
		if rel == "" {
			continue
		}
		st, err := os.Stat(filepath.Join(channelDir, filepath.FromSlash(rel)))
		if err != nil || st.Size() <= 0 {
			continue
		}
		return "../" + rel, st.Size(), true
	}
	return "", 0, false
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
