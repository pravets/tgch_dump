package fetch

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/gotd/td/tg"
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
		return d.onDelete(upd.ChannelID, upd.Messages)
	})
}

// onDelete marks deleted message IDs locally. IDs that were never dumped are
// skipped so one missing post does not abort the rest of the batch.
func (d *Daemon) onDelete(channelID int64, ids []int) error {
	w, ok := d.watcher(channelID)
	if !ok {
		return nil
	}
	l := d.channelLock(w.Slug)
	l.Lock()
	defer l.Unlock()
	for _, id := range ids {
		if err := d.Fetcher.Store.MarkDeleted(w.Slug, id); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		d.Fetcher.Progress.EventFor(w.Slug, fmt.Sprintf("delete #%d", id))
	}
	return nil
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
		// Album member: never write a per-message post under a wrong ID;
		// re-sync the channel so the whole album is fetched and grouped.
		_, err := d.Fetcher.Sync(ctx, w.Slug, w.Peer, 0)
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
