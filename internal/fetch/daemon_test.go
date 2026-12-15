package fetch

import (
	"context"
	"testing"

	"github.com/gotd/td/tg"

	"github.com/pravets/tgch_dump/internal/store"
)

func TestChannelIDOf(t *testing.T) {
	m := &tg.Message{PeerID: &tg.PeerChannel{ChannelID: 42}}
	id, ok := ChannelIDOf(m)
	if !ok || id != 42 {
		t.Fatalf("got %d %v", id, ok)
	}
	if _, ok := ChannelIDOf(&tg.Message{PeerID: &tg.PeerUser{UserID: 1}}); ok {
		t.Fatal("user peer must not match")
	}
}

func TestDaemonAlbumUpdateTriggersSync(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m12 := &tg.Message{ID: 12, GroupedID: 9, Message: "c", Date: 12, Post: true, PeerID: &tg.PeerChannel{ChannelID: 1}}
	m11 := &tg.Message{ID: 11, GroupedID: 9, Message: "b", Date: 11, Post: true, PeerID: &tg.PeerChannel{ChannelID: 1}}
	m10 := &tg.Message{ID: 10, GroupedID: 9, Message: "a", Date: 10, Post: true, PeerID: &tg.PeerChannel{ChannelID: 1}}
	api := &fakeAPI{msgs: []*tg.Message{m12, m11, m10}}
	d := &Daemon{
		Fetcher: &Fetcher{API: api, Store: s},
		Watched: map[int64]Watched{
			1: {Slug: "chan", ChannelID: 1, Peer: peer()},
		},
	}
	if err := d.onMessage(context.Background(), m12); err != nil {
		t.Fatal(err)
	}
	ids, err := s.IDs("chan")
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != 10 {
		t.Fatalf("post ids = %v", ids)
	}
	p, _, err := s.ReadPost("chan", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.AlbumIDs) != 3 || p.AlbumIDs[0] != 10 || p.AlbumIDs[2] != 12 {
		t.Fatalf("album ids = %v", p.AlbumIDs)
	}
	st, err := s.LoadState("chan")
	if err != nil {
		t.Fatal(err)
	}
	if st.LastMessageID != 12 {
		t.Fatalf("watermark = %d, want 12", st.LastMessageID)
	}
}

func TestDaemonSinglePostMessage(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := &tg.Message{ID: 5, Message: "hello", Date: 5, Post: true, PeerID: &tg.PeerChannel{ChannelID: 1}}
	api := &fakeAPI{msgs: []*tg.Message{m}}
	d := &Daemon{
		Fetcher: &Fetcher{API: api, Store: s},
		Watched: map[int64]Watched{
			1: {Slug: "chan", ChannelID: 1, Peer: peer()},
		},
	}
	if err := d.onMessage(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if !s.Exists("chan", 5) {
		t.Fatal("post 5 missing")
	}
	st, err := s.LoadState("chan")
	if err != nil {
		t.Fatal(err)
	}
	if st.LastMessageID != 5 {
		t.Fatalf("watermark = %d, want 5", st.LastMessageID)
	}
}

func TestDaemonIgnoresNonPostMessages(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := &tg.Message{ID: 6, Message: "not a post", Date: 6, PeerID: &tg.PeerChannel{ChannelID: 1}}
	api := &fakeAPI{msgs: []*tg.Message{m}}
	d := &Daemon{
		Fetcher: &Fetcher{API: api, Store: s},
		Watched: map[int64]Watched{
			1: {Slug: "chan", ChannelID: 1, Peer: peer()},
		},
	}
	if err := d.onMessage(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if s.Exists("chan", 6) {
		t.Fatal("non-post message was written as a post")
	}
	if api.calls != 0 {
		t.Fatalf("api calls = %d, want 0", api.calls)
	}
}
