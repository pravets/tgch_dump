package fetch

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/gotd/td/tg"

	"github.com/pravets/tgch_dump/internal/model"
)

type Watched struct {
	Slug      string
	ChannelID int64
	Peer      tg.InputPeerClass
}

func ChannelIDOf(m *tg.Message) (int64, bool) {
	if m == nil {
		return 0, false
	}
	p, ok := m.PeerID.(*tg.PeerChannel)
	if !ok {
		return 0, false
	}
	return p.ChannelID, true
}

// Daemon routes live updates and periodic rescans to per-channel Fetcher
// operations.
//
// Watched must be populated before RegisterHandlers/RunRescanLoop are started;
// after that it is treated as read-only (reads are still guarded by mu).
type Daemon struct {
	Fetcher  *Fetcher
	Watched  map[int64]Watched // channel id -> watcher
	Interval time.Duration

	mu    sync.Mutex // guards Watched reads and locks map
	locks map[string]*sync.Mutex

	bufMu     sync.Mutex // guards buffering flag and pending updates
	buffering bool
	pending   []bufferedUpdate
}

type bufferedUpdate struct {
	msg       *tg.Message
	deleteCID int64
	deleteIDs []int
}

// watcher returns the watcher registered for a channel.
func (d *Daemon) watcher(channelID int64) (Watched, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	w, ok := d.Watched[channelID]
	return w, ok
}

// channelLock returns the mutex serializing fetches for a slug. Different
// channels use independent locks so a network-bound Sync/Rescan on one channel
// never stalls live updates on another.
func (d *Daemon) channelLock(slug string) *sync.Mutex {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.locks == nil {
		d.locks = map[string]*sync.Mutex{}
	}
	l := d.locks[slug]
	if l == nil {
		l = &sync.Mutex{}
		d.locks[slug] = l
	}
	return l
}

// RegisterHandlers wires new/edit/delete updates into the fetcher.
func (d *Daemon) RegisterHandlers(disp *tg.UpdateDispatcher) {
	disp.OnNewChannelMessage(func(ctx context.Context, e tg.Entities, upd *tg.UpdateNewChannelMessage) error {
		if m, ok := upd.Message.(*tg.Message); ok {
			return d.onMessage(ctx, m)
		}
		return nil
	})
	disp.OnEditChannelMessage(func(ctx context.Context, e tg.Entities, upd *tg.UpdateEditChannelMessage) error {
		if m, ok := upd.Message.(*tg.Message); ok {
			return d.onMessage(ctx, m)
		}
		return nil
	})
	disp.OnDeleteChannelMessages(func(ctx context.Context, e tg.Entities, upd *tg.UpdateDeleteChannelMessages) error {
		return d.onDelete(ctx, upd.ChannelID, upd.Messages)
	})
}

// onDelete marks deleted message IDs locally. Single posts are marked deleted
// as before. For album members the owning post is rewritten from the surviving
// album messages, and the whole album is marked deleted only when no members
// remain. IDs that were never dumped are skipped so one missing post does not
// abort the rest of the batch.
func (d *Daemon) onDelete(ctx context.Context, channelID int64, ids []int) error {
	if d.bufferDelete(channelID, ids) {
		return nil
	}
	return d.processDelete(ctx, channelID, ids)
}

// BeginInitialSync enables buffering of live updates. Handlers should be
// registered after this call so updates arriving during the initial backfill
// are queued instead of racing with Sync.
func (d *Daemon) BeginInitialSync() {
	d.bufMu.Lock()
	d.buffering = true
	d.pending = nil
	d.bufMu.Unlock()
}

// EndInitialSync stops buffering and processes queued updates sequentially in
// arrival order. Buffering stays enabled while queued updates are drained, so
// live updates arriving during the flush are appended after the older buffered
// items and can never race ahead of them (and get overwritten by stale edits).
// The buffering flag is cleared atomically once no pending update remains.
func (d *Daemon) EndInitialSync(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	var firstErr error
	for {
		d.bufMu.Lock()
		if len(d.pending) == 0 {
			d.buffering = false
			d.bufMu.Unlock()
			return firstErr
		}
		pending := d.pending
		d.pending = nil
		d.bufMu.Unlock()

		for _, u := range pending {
			var err error
			if u.msg != nil {
				err = d.processMessage(ctx, u.msg)
			} else {
				err = d.processDelete(ctx, u.deleteCID, u.deleteIDs)
			}
			if err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
}

func (d *Daemon) bufferMessage(m *tg.Message) bool {
	cid, ok := ChannelIDOf(m)
	if !ok {
		return false
	}
	if _, watched := d.watcher(cid); !watched {
		return false
	}
	d.bufMu.Lock()
	defer d.bufMu.Unlock()
	if !d.buffering {
		return false
	}
	d.pending = append(d.pending, bufferedUpdate{msg: m})
	return true
}

func (d *Daemon) bufferDelete(channelID int64, ids []int) bool {
	if _, watched := d.watcher(channelID); !watched {
		return false
	}
	d.bufMu.Lock()
	defer d.bufMu.Unlock()
	if !d.buffering {
		return false
	}
	copied := append([]int(nil), ids...)
	d.pending = append(d.pending, bufferedUpdate{deleteCID: channelID, deleteIDs: copied})
	return true
}

// processDelete marks deleted message IDs locally. Single posts are marked deleted
// as before. For album members the owning post is rewritten from the surviving
// album messages, and the whole album is marked deleted only when no members
// remain. IDs that were never dumped are skipped so one missing post does not
// abort the rest of the batch.
func (d *Daemon) processDelete(ctx context.Context, channelID int64, ids []int) error {
	w, ok := d.watcher(channelID)
	if !ok {
		return nil
	}
	l := d.channelLock(w.Slug)
	l.Lock()
	defer l.Unlock()
	deletedSet := make(map[int]bool, len(ids))
	for _, id := range ids {
		deletedSet[id] = true
	}
	processed := map[int]bool{}
	for _, id := range ids {
		if processed[id] {
			continue
		}
		owner, found := d.findOwningPost(w.Slug, id)
		if !found {
			continue // ID was never dumped locally.
		}
		processed[id] = true
		if !isAlbumMember(owner, id) {
			if err := d.Fetcher.Store.MarkDeleted(w.Slug, owner.ID); err != nil {
				if os.IsNotExist(err) {
					continue
				}
				return err
			}
			d.Fetcher.Progress.EventFor(w.Slug, fmt.Sprintf("delete #%d", owner.ID))
			continue
		}
		if processed[owner.ID] && owner.ID != id {
			// Another member of this album was already handled in this batch.
			continue
		}
		processed[owner.ID] = true
		survivors := make([]int, 0, len(owner.AlbumIDs))
		for _, mid := range owner.AlbumIDs {
			if !deletedSet[mid] {
				survivors = append(survivors, mid)
			}
		}
		if len(survivors) == 0 {
			if err := d.Fetcher.Store.MarkDeleted(w.Slug, owner.ID); err != nil {
				if os.IsNotExist(err) {
					continue
				}
				return err
			}
			d.Fetcher.Progress.EventFor(w.Slug, fmt.Sprintf("delete #%d", owner.ID))
			continue
		}
		if err := d.rewriteAlbumAfterDelete(ctx, w, owner, survivors); err != nil {
			return err
		}
		d.Fetcher.Progress.EventFor(w.Slug, fmt.Sprintf("delete #%d", id))
	}
	return nil
}

func isAlbumMember(p model.Post, id int) bool {
	if len(p.AlbumIDs) == 0 {
		return false
	}
	for _, mid := range p.AlbumIDs {
		if mid == id {
			return true
		}
	}
	return false
}

// findOwningPost returns the stored post owning a message ID: either a post
// stored directly under that ID (single or canonical album post) or an album
// post whose AlbumIDs contain it.
func (d *Daemon) findOwningPost(slug string, id int) (model.Post, bool) {
	return findOwningPostIn(d.Fetcher.Store, slug, id)
}

// rewriteAlbumAfterDelete re-fetches the surviving album messages and rewrites
// the canonical album post under the lowest surviving ID. The old post file is
// removed (media files are retained on disk).
func (d *Daemon) rewriteAlbumAfterDelete(ctx context.Context, w Watched, owner model.Post, survivors []int) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if d.Fetcher.API == nil {
		// No API available: keep the existing post rather than deleting a
		// still-partially-existing album.
		return nil
	}
	msgs, err := d.Fetcher.fetchAlbumMessages(ctx, w.Peer, owner.AlbumIDs, survivors)
	if err != nil {
		return err
	}
	if len(msgs) == 0 {
		// Could not recover any surviving message; do not delete the album.
		return nil
	}
	st, err := d.Fetcher.Store.LoadState(w.Slug)
	if err != nil {
		return err
	}
	if _, err := d.Fetcher.processUnit(ctx, w.Slug, msgs, &st); err != nil {
		return err
	}
	newID := msgs[0].ID
	for _, m := range msgs {
		if m.ID < newID {
			newID = m.ID
		}
	}
	if newID != owner.ID {
		delete(st.Hashes, fmt.Sprint(owner.ID))
		if err := d.Fetcher.Store.RemovePost(w.Slug, owner.ID); err != nil {
			return err
		}
	}
	return d.Fetcher.Store.SaveState(w.Slug, st)
}

// fetchAlbumMessages fetches recent history and returns the messages whose IDs
// are in survivors (and which belong to the album's GroupedID). Albums are
// contiguous in channel history, so paging stops at the first message with a
// different GroupedID, is capped at maxAlbumPages, and honors ctx.
func (f *Fetcher) fetchAlbumMessages(ctx context.Context, ip tg.InputPeerClass, albumIDs, survivors []int) ([]*tg.Message, error) {
	if len(survivors) == 0 {
		return nil, nil
	}
	want := make(map[int]bool, len(survivors))
	for _, id := range survivors {
		want[id] = true
	}
	members := make(map[int]bool, len(albumIDs)+len(survivors))
	for _, id := range albumIDs {
		members[id] = true
	}
	for _, id := range survivors {
		members[id] = true
	}
	maxID := 0
	for _, id := range albumIDs {
		if id > maxID {
			maxID = id
		}
	}
	for _, id := range survivors {
		if id > maxID {
			maxID = id
		}
	}
	const maxAlbumPages = 5
	pages := 0
	var out []*tg.Message
	var albumGID int64
	haveGID := false
	offsetID := maxID + 1
	for len(out) < len(survivors) && pages < maxAlbumPages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		limit := len(survivors) + 10
		if limit < 20 {
			limit = 20
		}
		if limit > 100 {
			limit = 100
		}
		pages++
		resp, err := f.getHistory(ctx, &tg.MessagesGetHistoryRequest{
			Peer:     ip,
			OffsetID: offsetID,
			Limit:    limit,
		}, nil)
		if err != nil {
			return nil, err
		}
		page := toMessages(resultMessages(resp))
		if len(page) == 0 {
			break
		}
		lastID := 0
		boundary := false
		for _, m := range page {
			gid := groupedID(m)
			if !haveGID {
				if !members[m.ID] {
					boundary = true
					break
				}
				albumGID = gid
				haveGID = true
			} else if gid != albumGID {
				boundary = true
				break
			}
			if want[m.ID] {
				out = append(out, m)
				delete(want, m.ID)
			}
			if lastID == 0 || m.ID < lastID {
				lastID = m.ID
			}
		}
		if boundary || len(want) == 0 {
			break
		}
		if lastID == 0 || lastID == offsetID {
			break
		}
		offsetID = lastID
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// HandleMessage processes a single non-album message as its own post and
// advances the channel watermark.
func (f *Fetcher) HandleMessage(ctx context.Context, slug string, m *tg.Message) error {
	st, err := f.Store.LoadState(slug)
	if err != nil {
		return err
	}
	_, err = f.processUnit(ctx, slug, []*tg.Message{m}, &st)
	if err == nil {
		if m.ID > st.LastMessageID {
			st.LastMessageID = m.ID
			st.Messages++
		}
		err = f.Store.SaveState(slug, st)
	}
	return err
}

func (d *Daemon) onMessage(ctx context.Context, m *tg.Message) error {
	if d.bufferMessage(m) {
		return nil
	}
	return d.processMessage(ctx, m)
}

func (d *Daemon) processMessage(ctx context.Context, m *tg.Message) error {
	if m == nil || !m.Post {
		return nil // skip service-adjacent / non-post messages
	}
	cid, ok := ChannelIDOf(m)
	if !ok {
		return nil
	}
	w, ok := d.watcher(cid)
	if !ok {
		return nil
	}
	l := d.channelLock(w.Slug)
	l.Lock()
	defer l.Unlock()
	if groupedID(m) != 0 {
		// Album member edit: rewrite the stored canonical album post by ID
		// without being limited by the channel watermark. If the album is
		// not stored yet (new album), fall back to a channel Sync.
		handled, err := d.Fetcher.ProcessAlbumUpdate(ctx, w.Slug, w.Peer, m)
		if err != nil {
			return err
		}
		if handled {
			return nil
		}
		_, err = d.Fetcher.Sync(ctx, w.Slug, w.Peer, 0)
		return err
	}
	existed := d.Fetcher.Store.Exists(w.Slug, m.ID)
	if err := d.Fetcher.HandleMessage(ctx, w.Slug, m); err != nil {
		return err
	}
	if existed {
		d.Fetcher.Progress.EventFor(w.Slug, fmt.Sprintf("edit #%d", m.ID))
	} else {
		d.Fetcher.Progress.EventFor(w.Slug, fmt.Sprintf("new #%d", m.ID))
	}
	return nil
}

// RunRescanLoop periodically rescans each watched channel sequentially.
func (d *Daemon) RunRescanLoop(ctx context.Context, window int) {
	if d.Interval <= 0 {
		d.Interval = 10 * time.Minute
	}
	t := time.NewTicker(d.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			d.RescanAll(ctx, window)
		}
	}
}

func (d *Daemon) RescanAll(ctx context.Context, window int) {
	d.mu.Lock()
	watched := make([]Watched, 0, len(d.Watched))
	for _, w := range d.Watched {
		watched = append(watched, w)
	}
	d.mu.Unlock()
	for _, w := range watched {
		l := d.channelLock(w.Slug)
		l.Lock()
		_, err := d.Fetcher.Rescan(ctx, w.Slug, w.Peer, window)
		l.Unlock()
		if err != nil {
			slog.Warn("rescan failed", "slug", w.Slug, "err", err)
		}
	}
}
