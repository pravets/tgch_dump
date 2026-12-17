package fetch

import (
	"context"
	"fmt"
	"sort"

	"github.com/gotd/td/tg"

	"github.com/pravets/tgch_dump/internal/model"
	"github.com/pravets/tgch_dump/internal/store"
)

// findOwningPostIn returns the stored post owning a message ID: either a post
// stored directly under that ID (single or canonical album post) or an album
// post whose AlbumIDs contain it.
func findOwningPostIn(s *store.Store, slug string, id int) (model.Post, bool) {
	if s.Exists(slug, id) {
		if p, _, err := s.ReadPost(slug, id); err == nil {
			if isAlbumMember(p, id) || p.AlbumIDs == nil {
				return p, true
			}
		}
	}
	ids, err := s.IDs(slug)
	if err != nil {
		return model.Post{}, false
	}
	for _, pid := range ids {
		if pid == id {
			continue
		}
		p, _, err := s.ReadPost(slug, pid)
		if err != nil || p.Deleted {
			continue
		}
		if isAlbumMember(p, id) {
			return p, true
		}
	}
	if s.Exists(slug, id) {
		if p, _, err := s.ReadPost(slug, id); err == nil {
			return p, true
		}
	}
	return model.Post{}, false
}

// ProcessAlbumUpdate rewrites the canonical post of a stored album when one of
// its members is edited live. It fetches the album messages by ID around the
// album's highest member without applying the channel watermark restriction,
// so edits to old albums (outside the trailing rescan window) are not missed.
// It reports false when the message does not belong to a stored album, letting
// the caller fall back to a regular channel sync (e.g. a brand-new album).
// The channel watermark is never advanced.
func (f *Fetcher) ProcessAlbumUpdate(ctx context.Context, slug string, ip tg.InputPeerClass, live *tg.Message) (bool, error) {
	if live == nil || groupedID(live) == 0 {
		return false, nil
	}
	if f.API == nil || f.Store == nil {
		return false, nil
	}
	owner, found := findOwningPostIn(f.Store, slug, live.ID)
	if !found || owner.Deleted || len(owner.AlbumIDs) == 0 {
		return false, nil
	}

	albumIDs := append([]int(nil), owner.AlbumIDs...)
	hasLive := false
	for _, id := range albumIDs {
		if id == live.ID {
			hasLive = true
			break
		}
	}
	if !hasLive {
		return false, nil
	}

	fetched, err := f.fetchAlbumMessages(ctx, ip, albumIDs, albumIDs)
	if err != nil {
		return false, err
	}
	byID := make(map[int]*tg.Message, len(fetched)+1)
	for _, m := range fetched {
		byID[m.ID] = m
	}
	// The live update is authoritative for the edited member.
	byID[live.ID] = live

	msgs := make([]*tg.Message, 0, len(albumIDs))
	for _, id := range albumIDs {
		m := byID[id]
		if m == nil {
			// Incomplete album: do not rewrite a partial post.
			return false, nil
		}
		msgs = append(msgs, m)
	}
	sort.Slice(msgs, func(i, j int) bool { return msgs[i].ID < msgs[j].ID })
	newID := msgs[0].ID

	st, err := f.Store.LoadState(slug)
	if err != nil {
		return false, err
	}
	if _, err := f.processUnit(ctx, slug, msgs, &st); err != nil {
		return false, err
	}
	if newID != owner.ID {
		delete(st.Hashes, fmt.Sprint(owner.ID))
		if err := f.Store.RemovePost(slug, owner.ID); err != nil {
			return false, err
		}
	}
	if err := f.Store.SaveState(slug, st); err != nil {
		return false, err
	}
	f.Progress.EventFor(slug, fmt.Sprintf("edit #%d", newID))
	return true, nil
}
