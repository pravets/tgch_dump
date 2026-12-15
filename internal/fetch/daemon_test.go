package fetch

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gotd/td/tg"

	"github.com/pravets/tgch_dump/internal/model"
	"github.com/pravets/tgch_dump/internal/progress"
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

func TestDaemonDeleteSkipsMissingPost(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	post := model.Post{ID: 2, Source: "chan", Date: time.Unix(2, 0).UTC(), Body: "two"}
	if err := s.WritePost("chan", post, []byte("[]")); err != nil {
		t.Fatal(err)
	}
	d := &Daemon{
		Fetcher: &Fetcher{Store: s},
		Watched: map[int64]Watched{
			1: {Slug: "chan", ChannelID: 1, Peer: peer()},
		},
	}
	// ID 1 was never dumped locally; ID 2 exists and must still be marked.
	if err := d.onDelete(1, []int{1, 2}); err != nil {
		t.Fatalf("onDelete = %v", err)
	}
	p, _, err := s.ReadPost("chan", 2)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Deleted {
		t.Fatal("existing post was not marked deleted")
	}
}

func TestDaemonProgressEvents(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	p := progress.New(progress.Options{Mode: "plain", Out: &buf, IsTTY: false})
	f := &Fetcher{Store: s, Progress: p}
	d := &Daemon{
		Fetcher: f,
		Watched: map[int64]Watched{
			1: {Slug: "chan", ChannelID: 1, Peer: peer()},
		},
	}
	m := &tg.Message{ID: 5, Message: "hello", Date: 5, Post: true, PeerID: &tg.PeerChannel{ChannelID: 1}}
	if err := d.onMessage(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	m.Message = "hello edited"
	if err := d.onMessage(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if err := d.onDelete(1, []int{5}); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"[chan] new #5", "[chan] edit #5", "[chan] delete #5"} {
		if !strings.Contains(out, want) {
			t.Errorf("daemon events missing %q: %q", want, out)
		}
	}
}

func TestDaemonProgressOffWritesNothing(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	p := progress.New(progress.Options{Mode: "off", Out: &buf, IsTTY: true})
	d := &Daemon{
		Fetcher: &Fetcher{Store: s, Progress: p},
		Watched: map[int64]Watched{
			1: {Slug: "chan", ChannelID: 1, Peer: peer()},
		},
	}
	m := &tg.Message{ID: 5, Message: "hello", Date: 5, Post: true, PeerID: &tg.PeerChannel{ChannelID: 1}}
	if err := d.onMessage(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if err := d.onDelete(1, []int{5}); err != nil {
		t.Fatal(err)
	}
	if buf.Len() != 0 {
		t.Fatalf("off mode wrote %q", buf.String())
	}
}

func TestDaemonChannelLocksAreIndependent(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m12 := &tg.Message{ID: 12, GroupedID: 9, Message: "c", Date: 12, Post: true, PeerID: &tg.PeerChannel{ChannelID: 1}}
	m11 := &tg.Message{ID: 11, GroupedID: 9, Message: "b", Date: 11, Post: true, PeerID: &tg.PeerChannel{ChannelID: 1}}
	api := &fakeAPI{msgs: []*tg.Message{m12, m11}}
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	api.onCall = func(int) {
		once.Do(func() {
			close(entered)
			<-release
		})
	}
	d := &Daemon{
		Fetcher: &Fetcher{API: api, Store: s},
		Watched: map[int64]Watched{
			1: {Slug: "chan-a", ChannelID: 1, Peer: &tg.InputPeerChannel{ChannelID: 1, AccessHash: 1}},
			2: {Slug: "chan-b", ChannelID: 2, Peer: &tg.InputPeerChannel{ChannelID: 2, AccessHash: 2}},
		},
	}
	firstDone := make(chan error, 1)
	go func() { firstDone <- d.onMessage(context.Background(), m12) }()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("channel 1 sync did not start")
	}

	// While channel 1 is blocked inside Sync, a post on channel 2 must not wait
	// for the channel-1 lock.
	mB := &tg.Message{ID: 7, Message: "other", Date: 7, Post: true, PeerID: &tg.PeerChannel{ChannelID: 2}}
	secondDone := make(chan error, 1)
	go func() { secondDone <- d.onMessage(context.Background(), mB) }()
	select {
	case err := <-secondDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("channel 2 update blocked on channel 1 lock")
	}
	close(release)
	if err := <-firstDone; err != nil {
		t.Fatal(err)
	}
	if !s.Exists("chan-b", 7) {
		t.Fatal("channel 2 post missing")
	}
}
