package fetch

import (
	"context"
	"sync"
	"time"

	"github.com/gotd/td/tg"

	"github.com/pravets/tgch_dump/internal/store"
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

type Daemon struct {
	Fetcher  *Fetcher
	Watched  map[int64]Watched // channel id -> watcher
	Interval time.Duration

	mu sync.Mutex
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
		w, ok := d.Watched[upd.ChannelID]
		if !ok {
			return nil
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		for _, id := range upd.Messages {
			if err := d.Fetcher.Store.MarkDeleted(w.Slug, id); err != nil {
				return err
			}
		}
		return nil
	})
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
	w, ok := d.Watched[cid]
	if !ok {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if groupedID(m) != 0 {
		// Album member: never write a per-message post under a wrong ID;
		// re-sync the channel so the whole album is fetched and grouped.
		_, err := d.Fetcher.Sync(ctx, w.Slug, w.Peer, 0)
		return err
	}
	return d.Fetcher.HandleMessage(ctx, w.Slug, m)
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
	for _, w := range d.Watched {
		d.mu.Lock()
		_, _ = d.Fetcher.Rescan(ctx, w.Slug, w.Peer, window)
		d.mu.Unlock()
	}
}

var _ = store.SchemaVersion
