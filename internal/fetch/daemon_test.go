package fetch

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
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

func TestDaemonDeleteAlbumMemberKeepsSurvivors(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m12 := &tg.Message{ID: 12, GroupedID: 9, Message: "c", Date: 12, Post: true, PeerID: &tg.PeerChannel{ChannelID: 1}}
	m11 := &tg.Message{ID: 11, GroupedID: 9, Message: "b", Date: 11, Post: true, PeerID: &tg.PeerChannel{ChannelID: 1}}
	m10 := &tg.Message{ID: 10, GroupedID: 9, Message: "a", Date: 10, Post: true, PeerID: &tg.PeerChannel{ChannelID: 1}}
	api := &fakeAPI{msgs: []*tg.Message{m12, m11, m10}}
	f := &Fetcher{API: api, Store: s}
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err != nil {
		t.Fatal(err)
	}
	d := &Daemon{
		Fetcher: f,
		Watched: map[int64]Watched{
			1: {Slug: "chan", ChannelID: 1, Peer: peer()},
		},
	}

	// Deleting a non-canonical album member (11) must rewrite the album post
	// from survivors 10 and 12, not mark it deleted.
	if err := d.onDelete(1, []int{11}); err != nil {
		t.Fatal(err)
	}
	p10, _, err := s.ReadPost("chan", 10)
	if err != nil {
		t.Fatal(err)
	}
	if p10.Deleted || strings.Contains(p10.Body, "#deleted") {
		t.Fatalf("album post wrongly marked deleted: %+v", p10)
	}
	if len(p10.AlbumIDs) != 2 || p10.AlbumIDs[0] != 10 || p10.AlbumIDs[1] != 12 {
		t.Fatalf("album ids after delete = %v", p10.AlbumIDs)
	}
	if !strings.Contains(p10.Body, "a") || !strings.Contains(p10.Body, "c") || strings.Contains(p10.Body, "b") {
		t.Fatalf("album body after delete = %q", p10.Body)
	}

	// Deleting the canonical member (10) shifts the canonical post to 11,
	// removes the old post file, and keeps the album not deleted.
	if err := d.onDelete(1, []int{10}); err != nil {
		t.Fatal(err)
	}
	if s.Exists("chan", 10) {
		t.Fatal("old canonical post 10 still exists")
	}
	p12, _, err := s.ReadPost("chan", 12)
	if err != nil {
		t.Fatal(err)
	}
	if p12.Deleted || len(p12.AlbumIDs) != 1 || p12.AlbumIDs[0] != 12 {
		t.Fatalf("surviving album post = %+v", p12)
	}
	if !strings.Contains(p12.Body, "c") {
		t.Fatalf("surviving album body = %q", p12.Body)
	}
	if s.Exists("chan", 11) {
		t.Fatal("deleted member 11 was written as a post")
	}

	// Deleting the last remaining member marks the whole post deleted.
	if err := d.onDelete(1, []int{12}); err != nil {
		t.Fatal(err)
	}
	p12, _, err = s.ReadPost("chan", 12)
	if err != nil {
		t.Fatal(err)
	}
	if !p12.Deleted || !strings.Contains(p12.Body, "#deleted") {
		t.Fatalf("last album member delete = %+v", p12)
	}
}

func TestDaemonDeleteAlbumCanonicalKeepsMediaFiles(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m12 := &tg.Message{ID: 12, GroupedID: 9, Message: "c", Date: 12, Post: true, PeerID: &tg.PeerChannel{ChannelID: 1}}
	m11 := &tg.Message{ID: 11, GroupedID: 9, Message: "b", Date: 11, Post: true, PeerID: &tg.PeerChannel{ChannelID: 1}}
	m10 := &tg.Message{ID: 10, GroupedID: 9, Message: "a", Date: 10, Post: true, PeerID: &tg.PeerChannel{ChannelID: 1}}
	api := &fakeAPI{msgs: []*tg.Message{m12, m11, m10}}
	f := &Fetcher{API: api, Store: s}
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err != nil {
		t.Fatal(err)
	}
	mediaFile := filepath.Join(s.ChannelDir("chan"), "media", "10", "123.jpg")
	if err := os.MkdirAll(filepath.Dir(mediaFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mediaFile, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := &Daemon{
		Fetcher: f,
		Watched: map[int64]Watched{
			1: {Slug: "chan", ChannelID: 1, Peer: peer()},
		},
	}
	if err := d.onDelete(1, []int{10}); err != nil {
		t.Fatal(err)
	}
	if s.Exists("chan", 10) {
		t.Fatal("old canonical post 10 still exists")
	}
	p11, _, err := s.ReadPost("chan", 11)
	if err != nil {
		t.Fatal(err)
	}
	if p11.Deleted || len(p11.AlbumIDs) != 2 || p11.AlbumIDs[0] != 11 || p11.AlbumIDs[1] != 12 {
		t.Fatalf("new canonical album post = %+v", p11)
	}
	if !strings.Contains(p11.Body, "b") || !strings.Contains(p11.Body, "c") {
		t.Fatalf("new canonical body = %q", p11.Body)
	}
	if _, err := os.Stat(mediaFile); err != nil {
		t.Fatalf("media file was removed: %v", err)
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

func TestDaemonAlbumEditOutsideRescanWindowRewritesPost(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m12 := &tg.Message{ID: 12, GroupedID: 9, Message: "c", Date: 12, Post: true, PeerID: &tg.PeerChannel{ChannelID: 1}}
	m11 := &tg.Message{ID: 11, GroupedID: 9, Message: "b", Date: 11, Post: true, PeerID: &tg.PeerChannel{ChannelID: 1}}
	m10 := &tg.Message{ID: 10, GroupedID: 9, Message: "a", Date: 10, Post: true, PeerID: &tg.PeerChannel{ChannelID: 1}}
	api := &fakeAPI{msgs: []*tg.Message{m12, m11, m10}}
	f := &Fetcher{API: api, Store: s}
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err != nil {
		t.Fatal(err)
	}
	st, err := s.LoadState("chan")
	if err != nil {
		t.Fatal(err)
	}
	st.LastMessageID = 500
	st.Messages = 500
	if err := s.SaveState("chan", st); err != nil {
		t.Fatal(err)
	}

	// Edit an older album member live; sync from watermark 500 would not reach it.
	m11.Message = "b edited"
	live := &tg.Message{ID: 11, GroupedID: 9, Message: "b edited", Date: 11, Post: true, PeerID: &tg.PeerChannel{ChannelID: 1}}
	d := &Daemon{
		Fetcher: f,
		Watched: map[int64]Watched{
			1: {Slug: "chan", ChannelID: 1, Peer: peer()},
		},
	}
	if err := d.onMessage(context.Background(), live); err != nil {
		t.Fatalf("onMessage = %v", err)
	}
	p, _, err := s.ReadPost("chan", 10)
	if err != nil {
		t.Fatal(err)
	}
	if p.Deleted {
		t.Fatalf("album post marked deleted: %+v", p)
	}
	if len(p.AlbumIDs) != 3 || p.AlbumIDs[0] != 10 || p.AlbumIDs[2] != 12 {
		t.Fatalf("album ids = %v", p.AlbumIDs)
	}
	for _, want := range []string{"a", "b edited", "c"} {
		if !strings.Contains(p.Body, want) {
			t.Fatalf("album body missing %q: %q", want, p.Body)
		}
	}
	if strings.Contains(p.Body, "\nb\n") && !strings.Contains(p.Body, "b edited") {
		t.Fatalf("album body kept stale member: %q", p.Body)
	}
	ids, err := s.IDs("chan")
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != 10 {
		t.Fatalf("post ids = %v, want [10]", ids)
	}
	st, err = s.LoadState("chan")
	if err != nil {
		t.Fatal(err)
	}
	if st.LastMessageID != 500 {
		t.Fatalf("watermark changed to %d, want 500", st.LastMessageID)
	}
}

func TestDaemonBuffersUpdatesUntilInitialSyncEnds(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	prog := progress.New(progress.Options{Mode: "plain", Out: &buf, IsTTY: false})
	m := &tg.Message{ID: 7, Message: "live", Date: 7, Post: true, PeerID: &tg.PeerChannel{ChannelID: 1}}
	api := &fakeAPI{}
	d := &Daemon{
		Fetcher: &Fetcher{API: api, Store: s, Progress: prog},
		Watched: map[int64]Watched{
			1: {Slug: "chan", ChannelID: 1, Peer: peer()},
		},
	}

	d.BeginInitialSync()
	if err := d.onMessage(context.Background(), m); err != nil {
		t.Fatalf("buffered onMessage = %v", err)
	}
	if s.Exists("chan", 7) {
		t.Fatal("buffered update was written before initial sync finished")
	}
	st, err := s.LoadState("chan")
	if err != nil {
		t.Fatal(err)
	}
	if st.LastMessageID != 0 {
		t.Fatalf("watermark advanced during buffer: %d", st.LastMessageID)
	}
	if api.calls != 0 {
		t.Fatalf("buffered update hit API %d times", api.calls)
	}

	if err := d.EndInitialSync(context.Background()); err != nil {
		t.Fatalf("EndInitialSync = %v", err)
	}
	if !s.Exists("chan", 7) {
		t.Fatal("buffered update was not applied after initial sync")
	}
	st, err = s.LoadState("chan")
	if err != nil {
		t.Fatal(err)
	}
	if st.LastMessageID != 7 || st.Messages != 1 {
		t.Fatalf("state after flush = %+v", st)
	}
	if got := strings.Count(buf.String(), "[chan] new #7"); got != 1 {
		t.Fatalf("buffered update applied %d times (events: %q)", got, buf.String())
	}

	// Empty buffer path is a no-op.
	if err := d.EndInitialSync(context.Background()); err != nil {
		t.Fatalf("empty EndInitialSync = %v", err)
	}
}

func TestDaemonBuffersDeletesUntilInitialSyncEnds(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	post := model.Post{ID: 3, Source: "chan", Date: time.Unix(3, 0).UTC(), Body: "three"}
	if err := s.WritePost("chan", post, []byte("[]")); err != nil {
		t.Fatal(err)
	}
	d := &Daemon{
		Fetcher: &Fetcher{Store: s},
		Watched: map[int64]Watched{
			1: {Slug: "chan", ChannelID: 1, Peer: peer()},
		},
	}
	d.BeginInitialSync()
	if err := d.onDelete(1, []int{3}); err != nil {
		t.Fatal(err)
	}
	p, _, err := s.ReadPost("chan", 3)
	if err != nil {
		t.Fatal(err)
	}
	if p.Deleted {
		t.Fatal("buffered delete applied before initial sync finished")
	}
	if err := d.EndInitialSync(context.Background()); err != nil {
		t.Fatal(err)
	}
	p, _, err = s.ReadPost("chan", 3)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Deleted {
		t.Fatal("buffered delete was not applied after initial sync")
	}
}
