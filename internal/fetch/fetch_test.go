package fetch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"github.com/pravets/tgch_dump/internal/media"
	"github.com/pravets/tgch_dump/internal/model"
	"github.com/pravets/tgch_dump/internal/progress"
	"github.com/pravets/tgch_dump/internal/store"
)

type fakeAPI struct {
	msgs            []*tg.Message // newest-first, like Telegram
	items           []tg.MessageClass
	pages           [][]tg.MessageClass
	requests        []*tg.MessagesGetHistoryRequest
	floods          []error
	calls           int
	onCall          func(call int)
	count           int
	channelMessages bool
	failCall        int
	failErr         error
	maxPage         int
}

func (f *fakeAPI) MessagesGetHistory(ctx context.Context, req *tg.MessagesGetHistoryRequest) (tg.MessagesMessagesClass, error) {
	f.calls++
	if len(f.floods) > 0 {
		err := f.floods[0]
		f.floods = f.floods[1:]
		return nil, err
	}
	if f.failCall > 0 && f.calls == f.failCall {
		if f.failErr != nil {
			return nil, f.failErr
		}
		return nil, errors.New("fake api failure")
	}
	if f.onCall != nil {
		f.onCall(f.calls)
	}
	if len(f.pages) > 0 {
		p := f.pages[0]
		f.pages = f.pages[1:]
		return &tg.MessagesMessages{Messages: p}, nil
	}
	f.requests = append(f.requests, req)
	all := f.items
	if all == nil {
		for _, m := range f.msgs {
			all = append(all, m)
		}
	}
	var out []tg.MessageClass
	for _, m := range all {
		id := rawMessageID(m)
		if req.OffsetID > 0 && id >= req.OffsetID {
			continue
		}
		if req.MaxID > 0 && id >= req.MaxID {
			continue
		}
		if req.MinID > 0 && id <= req.MinID {
			continue
		}
		out = append(out, m)
		if req.Limit > 0 && len(out) >= req.Limit {
			break
		}
	}
	if f.maxPage > 0 && len(out) > f.maxPage {
		out = out[:f.maxPage]
	}
	if f.channelMessages {
		return &tg.MessagesChannelMessages{Messages: out, Count: f.count}, nil
	}
	if f.count > 0 {
		return &tg.MessagesMessagesSlice{Messages: out, Count: f.count}, nil
	}
	return &tg.MessagesMessages{Messages: out}, nil
}

func msg(id int, text string) *tg.Message {
	return &tg.Message{ID: id, Message: text, Date: id}
}

func peer() tg.InputPeerClass {
	return &tg.InputPeerChannel{ChannelID: 1, AccessHash: 1}
}

func TestEncodeUnitIsJSONArray(t *testing.T) {
	u := Group([]*tg.Message{msg(2, "b"), msg(1, "a")})
	raw, err := encodeUnit(u[1])
	if err != nil {
		t.Fatal(err)
	}
	var arr []map[string]any
	if err := json.Unmarshal(raw, &arr); err != nil {
		t.Fatalf("not a JSON array: %v: %s", err, raw)
	}
	if len(arr) != 1 {
		t.Fatalf("len = %d", len(arr))
	}
	if arr[0]["@type"] != "message" {
		t.Fatalf("@type = %v", arr[0]["@type"])
	}
}

func TestSyncFullThenIncremental(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	api := &fakeAPI{msgs: []*tg.Message{msg(3, "three"), msg(2, "two"), msg(1, "one")}}
	f := &Fetcher{API: api, Store: s}

	res, err := f.Sync(context.Background(), "chan", peer(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if res != (SyncResult{Added: 3}) {
		t.Fatalf("first sync = %+v", res)
	}
	for _, id := range []int{1, 2, 3} {
		if !s.Exists("chan", id) {
			t.Fatalf("post %d missing", id)
		}
	}
	p, _, err := s.ReadPost("chan", 2)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.Body, "two") {
		t.Fatalf("body = %q", p.Body)
	}
	st, err := s.LoadState("chan")
	if err != nil {
		t.Fatal(err)
	}
	if st.LastMessageID != 3 || len(st.Hashes) != 3 {
		t.Fatalf("state = %+v", st)
	}

	api.msgs = append([]*tg.Message{msg(4, "four")}, api.msgs...)
	res, err = f.Sync(context.Background(), "chan", peer(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if res != (SyncResult{Added: 1}) {
		t.Fatalf("incremental sync = %+v", res)
	}
	st, _ = s.LoadState("chan")
	if st.LastMessageID != 4 || len(st.Hashes) != 4 {
		t.Fatalf("state after inc = %+v", st)
	}
	if !s.Exists("chan", 4) {
		t.Fatal("post 4 missing")
	}
}

func TestSyncAlbums(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	api := &fakeAPI{msgs: []*tg.Message{
		{ID: 12, GroupedID: 9, Message: "c", Date: 12},
		{ID: 11, GroupedID: 9, Message: "b", Date: 11},
		{ID: 10, GroupedID: 9, Message: "a", Date: 10},
		msg(9, "single"),
	}}
	f := &Fetcher{API: api, Store: s}
	res, err := f.Sync(context.Background(), "chan", peer(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if res != (SyncResult{Added: 2}) {
		t.Fatalf("sync = %+v", res)
	}
	if !s.Exists("chan", 10) || s.Exists("chan", 11) || s.Exists("chan", 12) {
		ids, _ := s.IDs("chan")
		t.Fatalf("ids = %v", ids)
	}
	p, _, err := s.ReadPost("chan", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.AlbumIDs) != 3 || p.AlbumIDs[0] != 10 || p.AlbumIDs[2] != 12 {
		t.Fatalf("album ids = %v", p.AlbumIDs)
	}
}

func TestRescanEditAndDelete(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	api := &fakeAPI{msgs: []*tg.Message{msg(3, "three"), msg(2, "two"), msg(1, "one")}}
	f := &Fetcher{API: api, Store: s}
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err != nil {
		t.Fatal(err)
	}

	api.msgs[1].Message = "two edited" // edit id 2
	api.msgs = api.msgs[:2]            // delete id 1
	res, err := f.Rescan(context.Background(), "chan", peer(), 100)
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 0 || res.Updated != 1 || res.Deleted != 1 {
		t.Fatalf("rescan = %+v", res)
	}
	p, _, err := s.ReadPost("chan", 2)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.Body, "two edited") {
		t.Fatalf("post 2 body = %q", p.Body)
	}
	p1, _, err := s.ReadPost("chan", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !p1.Deleted || !strings.Contains(p1.Body, "#deleted") {
		t.Fatalf("post 1 = %+v", p1)
	}

	// Second rescan: nothing changed, deleted post isn't counted again.
	res, err = f.Rescan(context.Background(), "chan", peer(), 100)
	if err != nil {
		t.Fatal(err)
	}
	if res != (SyncResult{}) {
		t.Fatalf("second rescan = %+v", res)
	}
}

func TestGetHistoryWaitsOutFloodWait(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	api := &fakeAPI{
		msgs:   []*tg.Message{msg(1, "one")},
		floods: []error{tgerr.New(420, "FLOOD_WAIT_7")},
	}
	f := &Fetcher{API: api, Store: s}
	var waits []time.Duration
	stateSavedBeforeSleep := false
	f.sleep = func(ctx context.Context, d time.Duration) error {
		if _, err := os.Stat(filepath.Join(s.ChannelDir("chan"), "state.json")); err == nil {
			stateSavedBeforeSleep = true
		}
		waits = append(waits, d)
		return nil
	}
	res, err := f.Sync(context.Background(), "chan", peer(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 1 {
		t.Fatalf("sync = %+v", res)
	}
	if len(waits) != 1 || waits[0] != 7*time.Second {
		t.Fatalf("waits = %v", waits)
	}
	if !stateSavedBeforeSleep {
		t.Fatal("state was not saved before sleeping on FLOOD_WAIT")
	}
}

func TestGetHistoryNonFloodErrorNotRetried(t *testing.T) {
	api := &fakeAPI{floods: []error{errors.New("boom")}}
	f := &Fetcher{API: api, Store: mustStore(t)}
	slept := false
	f.sleep = func(context.Context, time.Duration) error { slept = true; return nil }
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
	if slept {
		t.Fatal("slept on a non-flood error")
	}
}

func TestGetHistoryFloodWaitHonorsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	api := &fakeAPI{floods: []error{tgerr.New(420, "FLOOD_WAIT_1")}}
	f := &Fetcher{API: api, Store: mustStore(t)}
	if _, err := f.Sync(ctx, "chan", peer(), 0); err == nil {
		t.Fatal("expected context error")
	}
}

func TestSyncAlbumAcrossPages(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	m12 := &tg.Message{ID: 12, GroupedID: 9, Message: "c", Date: 12}
	m11 := &tg.Message{ID: 11, GroupedID: 9, Message: "b", Date: 11}
	m10 := &tg.Message{ID: 10, GroupedID: 9, Message: "a", Date: 10}
	api := &fakeAPI{
		pages: [][]tg.MessageClass{{m12, m11}, {m10}, {}},
		msgs:  []*tg.Message{m12, m11, m10},
	}
	f := &Fetcher{API: api, Store: s}
	res, err := f.Sync(context.Background(), "chan", peer(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if res != (SyncResult{Added: 1}) {
		t.Fatalf("sync = %+v", res)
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
	st, _ := s.LoadState("chan")
	if st.LastMessageID != 12 || len(st.Hashes) != 1 || st.Hashes["10"] == "" {
		t.Fatalf("state = %+v", st)
	}
}

func TestRescanPartialAlbumSingleMember(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	m12 := &tg.Message{ID: 12, GroupedID: 9, Message: "c", Date: 12}
	m11 := &tg.Message{ID: 11, GroupedID: 9, Message: "b", Date: 11}
	m10 := &tg.Message{ID: 10, GroupedID: 9, Message: "a", Date: 10}
	api := &fakeAPI{msgs: []*tg.Message{m12, m11, m10}}
	f := &Fetcher{API: api, Store: s}
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err != nil {
		t.Fatal(err)
	}
	m12.Message = "c edited"
	// Window of 1 contains only the newest album member (id 12), but the
	// surrounding history reveals the complete album: it must be rewritten
	// as the canonical album post under id 10, not skipped or stored under 12.
	res, err := f.Rescan(context.Background(), "chan", peer(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 0 || res.Updated != 1 || res.Deleted != 0 {
		t.Fatalf("rescan = %+v", res)
	}
	if s.Exists("chan", 12) {
		t.Fatal("partial album was rewritten under id 12")
	}
	if !s.Exists("chan", 10) {
		t.Fatal("existing album post was deleted")
	}
	p, _, err := s.ReadPost("chan", 10)
	if err != nil {
		t.Fatal(err)
	}
	if p.Deleted {
		t.Fatal("existing album post marked deleted")
	}
	if !strings.Contains(p.Body, "c edited") || len(p.AlbumIDs) != 3 {
		t.Fatalf("album post not rewritten from full album: %+v", p)
	}
	ids, _ := s.IDs("chan")
	if len(ids) != 1 || ids[0] != 10 {
		t.Fatalf("post ids = %v", ids)
	}
}

func TestRescanLargeWindowPaginatesAndKeepsOlderPosts(t *testing.T) {
	s := mustStore(t)
	msgs := make([]*tg.Message, 0, 150)
	for id := 150; id >= 1; id-- {
		msgs = append(msgs, msg(id, "m"))
	}
	api := &fakeAPI{msgs: msgs}
	f := &Fetcher{API: api, Store: s}
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err != nil {
		t.Fatal(err)
	}
	api.requests = nil
	// Edit the oldest message in the 150-message window (second page).
	for _, m := range api.msgs {
		if m.ID == 1 {
			m.Message = "m1 edited"
		}
	}
	res, err := f.Rescan(context.Background(), "chan", peer(), 150)
	if err != nil {
		t.Fatal(err)
	}
	if res.Updated != 1 || res.Deleted != 0 {
		t.Fatalf("rescan = %+v, want updated=1 deleted=0", res)
	}
	if len(api.requests) != 2 {
		t.Fatalf("rescan history requests = %d, want 2 pages", len(api.requests))
	}
	if api.requests[0].Limit != 100 || api.requests[1].Limit != 50 || api.requests[1].OffsetID == 0 {
		t.Fatalf("rescan requests = %+v", api.requests)
	}
	p1, _, err := s.ReadPost("chan", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p1.Body, "m1 edited") {
		t.Fatalf("oldest window post not updated: %q", p1.Body)
	}
	ids, _ := s.IDs("chan")
	if len(ids) != 150 {
		t.Fatalf("post count = %d, want 150", len(ids))
	}
	for _, id := range ids {
		p, _, err := s.ReadPost("chan", id)
		if err != nil {
			t.Fatal(err)
		}
		if p.Deleted {
			t.Fatalf("post %d falsely marked deleted after paginated rescan", id)
		}
	}
}

func TestRescanShortServerPagesDoNotSweepOlderPosts(t *testing.T) {
	s := mustStore(t)
	msgs := make([]*tg.Message, 0, 200)
	for id := 200; id >= 1; id-- {
		msgs = append(msgs, msg(id, "m"))
	}
	api := &fakeAPI{msgs: msgs}
	f := &Fetcher{API: api, Store: s}
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err != nil {
		t.Fatal(err)
	}
	// Server caps every response at 50 messages even when 100 are requested
	// and more history exists; window 150 must still paginate to 150.
	api.maxPage = 50
	api.requests = nil
	for _, m := range api.msgs {
		if m.ID == 51 {
			m.Message = "m51 edited"
		}
	}
	res, err := f.Rescan(context.Background(), "chan", peer(), 150)
	if err != nil {
		t.Fatal(err)
	}
	if res.Updated != 1 || res.Deleted != 0 {
		t.Fatalf("rescan = %+v, want updated=1 deleted=0", res)
	}
	if len(api.requests) != 3 {
		t.Fatalf("rescan history requests = %d, want 3 short pages", len(api.requests))
	}
	p51, _, err := s.ReadPost("chan", 51)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p51.Body, "m51 edited") {
		t.Fatalf("third page post not updated: %q", p51.Body)
	}
	ids, _ := s.IDs("chan")
	if len(ids) != 200 {
		t.Fatalf("post count = %d, want 200", len(ids))
	}
	for _, id := range ids {
		p, _, err := s.ReadPost("chan", id)
		if err != nil {
			t.Fatal(err)
		}
		if p.Deleted {
			t.Fatalf("post %d falsely marked deleted with short server pages", id)
		}
	}
}

func TestSyncMediaFalseThenTrueDownloadsAndRewrites(t *testing.T) {
	s := mustStore(t)
	doc := &tg.Document{ID: 55, MimeType: "application/octet-stream", Size: 4, Date: 5, AccessHash: 7}
	m := &tg.Message{
		ID:      5,
		Message: "with doc",
		Date:    5,
		Media:   &tg.MessageMediaDocument{Document: doc},
	}
	api := &fakeAPI{msgs: []*tg.Message{m}, count: 1}
	dl := &fakeMediaDL{}
	f := &Fetcher{API: api, Store: s, Media: dl, WithMedia: false}
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err != nil {
		t.Fatal(err)
	}
	if dl.calls != 0 {
		t.Fatalf("media downloaded with WithMedia=false: calls=%d", dl.calls)
	}
	p, _, err := s.ReadPost("chan", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Media) != 0 {
		t.Fatalf("post media = %+v, want none", p.Media)
	}

	// Enabling media later must re-process the hash-matching post and fetch
	// its missing media, rewriting the markdown.
	f.WithMedia = true
	res, err := f.Sync(context.Background(), "chan", peer(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if dl.calls != 1 || res.Media != 1 || res.Updated != 1 {
		t.Fatalf("sync with media = %+v, dl.calls=%d", res, dl.calls)
	}
	p, _, err = s.ReadPost("chan", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Media) != 1 || p.Media[0].FileID != 55 {
		t.Fatalf("post media = %+v", p.Media)
	}
	if !strings.Contains(p.Body, "![document](../media/5/55.bin)") {
		t.Fatalf("body missing media link: %q", p.Body)
	}
	if _, err := os.Stat(filepath.Join(s.ChannelDir("chan"), "media/5/55.bin")); err != nil {
		t.Fatal(err)
	}

	// Third pass with media already on disk must not re-download or rewrite.
	res, err = f.Sync(context.Background(), "chan", peer(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if dl.calls != 1 || res != (SyncResult{}) {
		t.Fatalf("third sync = %+v, dl.calls=%d", res, dl.calls)
	}
}

func TestSyncWithMediaFalsePreservesExistingMediaLinks(t *testing.T) {
	s := mustStore(t)
	doc := &tg.Document{ID: 55, MimeType: "application/octet-stream", Size: 4, Date: 5, AccessHash: 7}
	m := &tg.Message{
		ID:      5,
		Message: "with doc",
		Date:    5,
		Media:   &tg.MessageMediaDocument{Document: doc},
	}
	api := &fakeAPI{msgs: []*tg.Message{m}, count: 1}
	dl := &fakeMediaDL{}
	f := &Fetcher{API: api, Store: s, Media: dl, WithMedia: true}
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err != nil {
		t.Fatal(err)
	}
	if dl.calls != 1 {
		t.Fatalf("initial download calls = %d", dl.calls)
	}
	p, _, err := s.ReadPost("chan", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Media) != 1 || !strings.Contains(p.Body, "![document](../media/5/55.bin)") {
		t.Fatalf("initial post = %+v", p)
	}

	// Edit the text, then sync with --media=false: the rewrite must preserve
	// the existing media references and body link (and not re-download).
	m.Message = "with doc edited"
	f.WithMedia = false
	res, err := f.Sync(context.Background(), "chan", peer(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Updated != 1 || res.Media != 0 || dl.calls != 1 {
		t.Fatalf("no-media sync = %+v, dl.calls=%d", res, dl.calls)
	}
	p, _, err = s.ReadPost("chan", 5)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.Body, "with doc edited") {
		t.Fatalf("body not updated: %q", p.Body)
	}
	if !strings.Contains(p.Body, "![document](../media/5/55.bin)") {
		t.Fatalf("media link dropped on --media=false rewrite: %q", p.Body)
	}
	if len(p.Media) != 1 || p.Media[0].FileID != 55 || p.Media[0].File != "media/5/55.bin" {
		t.Fatalf("media frontmatter lost: %+v", p.Media)
	}
	if _, err := os.Stat(filepath.Join(s.ChannelDir("chan"), "media/5/55.bin")); err != nil {
		t.Fatal(err)
	}
}

func TestRescanCompleteAlbumWindow(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	m21 := &tg.Message{ID: 21, GroupedID: 5, Message: "b", Date: 21}
	m20 := &tg.Message{ID: 20, GroupedID: 5, Message: "a", Date: 20}
	api := &fakeAPI{msgs: []*tg.Message{m21, m20}}
	f := &Fetcher{API: api, Store: s}
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err != nil {
		t.Fatal(err)
	}
	m20.Message = "a edited"
	res, err := f.Rescan(context.Background(), "chan", peer(), 100)
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 0 || res.Updated != 1 || res.Deleted != 0 {
		t.Fatalf("rescan = %+v", res)
	}
	ids, _ := s.IDs("chan")
	if len(ids) != 1 || ids[0] != 20 {
		t.Fatalf("post ids = %v", ids)
	}
	p, _, err := s.ReadPost("chan", 20)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.Body, "a edited") || len(p.AlbumIDs) != 2 {
		t.Fatalf("post = %+v", p)
	}
}

func TestSyncServiceOnlyPage(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc8 := &tg.MessageService{ID: 8}
	svc7 := &tg.MessageService{ID: 7}
	m6 := msg(6, "six")
	m5 := msg(5, "five")
	api := &fakeAPI{
		pages: [][]tg.MessageClass{{svc8, svc7}, {m6, m5}, {}},
		msgs:  []*tg.Message{m6, m5},
	}
	f := &Fetcher{API: api, Store: s}
	res, err := f.Sync(context.Background(), "chan", peer(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if res != (SyncResult{Added: 2}) {
		t.Fatalf("sync = %+v", res)
	}
	ids, _ := s.IDs("chan")
	if len(ids) != 2 || ids[0] != 5 || ids[1] != 6 {
		t.Fatalf("post ids = %v", ids)
	}
}

func TestSyncPersistsWatermarkMidLoop(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ms := []*tg.Message{msg(5, "five"), msg(4, "four"), msg(3, "three"), msg(2, "two"), msg(1, "one")}
	api := &fakeAPI{
		pages: [][]tg.MessageClass{
			{ms[0], ms[1]},
			{ms[2], ms[3], ms[4]},
			{},
		},
		msgs: ms,
	}
	var seenLast int
	api.onCall = func(call int) {
		if call == 2 {
			st, err := s.LoadState("chan")
			if err != nil {
				t.Fatal(err)
			}
			seenLast = st.LastMessageID
		}
	}
	f := &Fetcher{API: api, Store: s}
	res, err := f.Sync(context.Background(), "chan", peer(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 5 {
		t.Fatalf("sync = %+v", res)
	}
	if seenLast != 0 {
		t.Fatalf("mid-sync persisted LastMessageID = %d, want 0 (original watermark)", seenLast)
	}
	st, err := s.LoadState("chan")
	if err != nil {
		t.Fatal(err)
	}
	if st.LastMessageID != 5 {
		t.Fatalf("final watermark = %d, want 5", st.LastMessageID)
	}
}

func TestSyncErrorMidPassKeepsWatermark(t *testing.T) {
	s := mustStore(t)
	msgs := make([]*tg.Message, 0, 150)
	for id := 150; id >= 1; id-- {
		msgs = append(msgs, msg(id, "m"))
	}
	api := &fakeAPI{msgs: msgs, failCall: 2}
	f := &Fetcher{API: api, Store: s}
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err == nil {
		t.Fatal("expected error on second history page")
	}
	st, err := s.LoadState("chan")
	if err != nil {
		t.Fatal(err)
	}
	if st.LastMessageID != 0 || st.Messages != 0 {
		t.Fatalf("state after failed pass = %+v, want watermark/messages held at 0", st)
	}
	// Recover and run again: all remaining older history must be fetched.
	api.failCall = 0
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err != nil {
		t.Fatal(err)
	}
	st, err = s.LoadState("chan")
	if err != nil {
		t.Fatal(err)
	}
	if st.LastMessageID != 150 || st.Messages != 150 {
		t.Fatalf("state after recovery = %+v", st)
	}
	ids, err := s.IDs("chan")
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 150 || ids[0] != 1 || ids[149] != 150 {
		t.Fatalf("post ids count=%d first/last=%v", len(ids), ids)
	}
}

func TestRescanDeletesStaleAlbumFragmentPost(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	m12 := &tg.Message{ID: 12, GroupedID: 9, Message: "c", Date: 12}
	m11 := &tg.Message{ID: 11, GroupedID: 9, Message: "b", Date: 11}
	m10 := &tg.Message{ID: 10, GroupedID: 9, Message: "a", Date: 10}
	api := &fakeAPI{msgs: []*tg.Message{m12, m11, m10}}
	f := &Fetcher{API: api, Store: s}
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err != nil {
		t.Fatal(err)
	}
	// Simulate a stale fragment post stored under a non-min album member ID.
	stale := model.Post{ID: 11, Source: "chan", Date: time.Unix(11, 0).UTC(), Body: "stale fragment"}
	if err := s.WritePost("chan", stale, []byte(`[]`)); err != nil {
		t.Fatal(err)
	}
	st, err := s.LoadState("chan")
	if err != nil {
		t.Fatal(err)
	}
	st.Hashes["11"] = "stale"
	if err := s.SaveState("chan", st); err != nil {
		t.Fatal(err)
	}

	res, err := f.Rescan(context.Background(), "chan", peer(), 100)
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 0 || res.Updated != 0 || res.Deleted != 1 {
		t.Fatalf("rescan = %+v", res)
	}
	p11, _, err := s.ReadPost("chan", 11)
	if err != nil {
		t.Fatal(err)
	}
	if !p11.Deleted || !strings.Contains(p11.Body, "#deleted") {
		t.Fatalf("stale fragment post = %+v", p11)
	}
	p10, _, err := s.ReadPost("chan", 10)
	if err != nil {
		t.Fatal(err)
	}
	if p10.Deleted {
		t.Fatal("complete album post 10 was deleted")
	}
}

func TestRescanCompletenessCountsRawServiceMessages(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	m12 := msg(12, "twelve")
	svc11 := &tg.MessageService{ID: 11}
	m10 := msg(10, "ten")
	api := &fakeAPI{items: []tg.MessageClass{m12, svc11, m10}}
	f := &Fetcher{API: api, Store: s}
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err != nil {
		t.Fatal(err)
	}
	// Window of 2 raw messages is [m12, svc11], full, so post 10 is older
	// than the window and must not be swept.
	res, err := f.Rescan(context.Background(), "chan", peer(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if res != (SyncResult{}) {
		t.Fatalf("rescan = %+v", res)
	}
	p10, _, err := s.ReadPost("chan", 10)
	if err != nil {
		t.Fatal(err)
	}
	if p10.Deleted {
		t.Fatal("post 10 older than full raw window was marked deleted")
	}
}

func TestRescanEmptyHistoryKeepsPosts(t *testing.T) {
	s := mustStore(t)
	api := &fakeAPI{msgs: []*tg.Message{msg(3, "three"), msg(2, "two"), msg(1, "one")}}
	f := &Fetcher{API: api, Store: s}
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err != nil {
		t.Fatal(err)
	}
	before, err := s.LoadState("chan")
	if err != nil {
		t.Fatal(err)
	}

	// Server returns zero raw messages (glitch/empty): nothing may be marked
	// deleted and state must stay untouched.
	api.msgs = nil
	res, err := f.Rescan(context.Background(), "chan", peer(), 100)
	if err != nil {
		t.Fatal(err)
	}
	if res != (SyncResult{}) {
		t.Fatalf("rescan = %+v", res)
	}
	for _, id := range []int{1, 2, 3} {
		p, _, err := s.ReadPost("chan", id)
		if err != nil {
			t.Fatal(err)
		}
		if p.Deleted || strings.Contains(p.Body, "#deleted") {
			t.Fatalf("post %d was wrongly marked deleted: %+v", id, p)
		}
	}
	after, err := s.LoadState("chan")
	if err != nil {
		t.Fatal(err)
	}
	if after.LastMessageID != before.LastMessageID || len(after.Hashes) != len(before.Hashes) {
		t.Fatalf("state changed: before=%+v after=%+v", before, after)
	}
}

func TestRescanRevivesDeletedPost(t *testing.T) {
	s := mustStore(t)
	api := &fakeAPI{msgs: []*tg.Message{msg(3, "three"), msg(2, "two"), msg(1, "one")}}
	f := &Fetcher{API: api, Store: s}
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkDeleted("chan", 2); err != nil {
		t.Fatal(err)
	}
	p, _, err := s.ReadPost("chan", 2)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Deleted || !strings.Contains(p.Body, "#deleted") {
		t.Fatalf("precondition: post 2 not marked deleted: %+v", p)
	}

	// Server still has the post with the same content: rescan must restore it.
	res, err := f.Rescan(context.Background(), "chan", peer(), 100)
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 0 || res.Updated != 1 || res.Deleted != 0 {
		t.Fatalf("rescan = %+v", res)
	}
	p, _, err = s.ReadPost("chan", 2)
	if err != nil {
		t.Fatal(err)
	}
	if p.Deleted || strings.Contains(p.Body, "#deleted") {
		t.Fatalf("post 2 was not revived: %+v", p)
	}
	if !strings.Contains(p.Body, "two") {
		t.Fatalf("post 2 body = %q", p.Body)
	}
}

func TestSyncLimitDoesNotTruncateHistory(t *testing.T) {
	s := mustStore(t)
	msgs := make([]*tg.Message, 0, 150)
	for id := 150; id >= 1; id-- {
		msgs = append(msgs, msg(id, "m"))
	}
	api := &fakeAPI{msgs: msgs}
	f := &Fetcher{API: api, Store: s}

	res, err := f.Sync(context.Background(), "chan", peer(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 2 {
		t.Fatalf("limited sync = %+v", res)
	}
	ids, err := s.IDs("chan")
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 || ids[0] != 149 || ids[1] != 150 {
		t.Fatalf("limited post ids = %v", ids)
	}
	st, err := s.LoadState("chan")
	if err != nil {
		t.Fatal(err)
	}
	if st.LastMessageID != 0 {
		t.Fatalf("watermark advanced on limited pass: %d", st.LastMessageID)
	}

	// A following full sync must still reach all older history.
	res, err = f.Sync(context.Background(), "chan", peer(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 148 || res.Updated != 2 || res.Deleted != 0 {
		t.Fatalf("full sync after limited = %+v", res)
	}
	ids, err = s.IDs("chan")
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 150 {
		t.Fatalf("post count = %d, want 150", len(ids))
	}
	st, err = s.LoadState("chan")
	if err != nil {
		t.Fatal(err)
	}
	if st.LastMessageID != 150 {
		t.Fatalf("watermark = %d, want 150", st.LastMessageID)
	}
}

func TestSyncHonorsRescanWindow(t *testing.T) {
	s := mustStore(t)
	m3, m2, m1 := msg(3, "three"), msg(2, "two"), msg(1, "one")
	api := &fakeAPI{msgs: []*tg.Message{m3, m2, m1}}
	f := &Fetcher{API: api, Store: s, RescanWindow: 1}
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err != nil {
		t.Fatal(err)
	}
	// Edit both an old message (outside window=1) and the newest one.
	m2.Message = "two edited"
	m3.Message = "three edited"
	res, err := f.Sync(context.Background(), "chan", peer(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Updated != 1 || res.Added != 0 {
		t.Fatalf("sync with rescan window 1 = %+v", res)
	}
	p3, _, err := s.ReadPost("chan", 3)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p3.Body, "three edited") {
		t.Fatalf("post 3 not updated: %q", p3.Body)
	}
	p2, _, err := s.ReadPost("chan", 2)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(p2.Body, "two edited") {
		t.Fatalf("post 2 updated outside rescan window: %q", p2.Body)
	}
	if len(api.requests) == 0 {
		t.Fatal("no history requests recorded")
	}
	last := api.requests[len(api.requests)-1]
	if last.Limit != 1 {
		t.Fatalf("rescan request limit = %d, want 1", last.Limit)
	}
}

func TestSyncProgressPlainAndOff(t *testing.T) {
	// Plain mode reports channel start, final percentage/speed/ETA and summary.
	s := mustStore(t)
	api := &fakeAPI{
		msgs:            []*tg.Message{msg(3, "three"), msg(2, "two"), msg(1, "one")},
		count:           3,
		channelMessages: true,
	}
	var buf bytes.Buffer
	p := progress.New(progress.Options{Mode: "plain", Out: &buf, IsTTY: false})
	f := &Fetcher{API: api, Store: s, Progress: p}
	res, err := f.Sync(context.Background(), "chan", peer(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 3 {
		t.Fatalf("sync = %+v", res)
	}
	out := buf.String()
	for _, want := range []string{"[chan] start: 0/3", "chan", "3/3 (100%)", "%", "msg/s", "ETA", "[chan] done:"} {
		if !strings.Contains(out, want) {
			t.Errorf("plain progress output missing %q: %q", want, out)
		}
	}

	// Off mode writes nothing.
	s2 := mustStore(t)
	api2 := &fakeAPI{msgs: []*tg.Message{msg(1, "one")}, count: 1}
	var offBuf bytes.Buffer
	pOff := progress.New(progress.Options{Mode: "off", Out: &offBuf, IsTTY: true})
	f2 := &Fetcher{API: api2, Store: s2, Progress: pOff}
	if _, err := f2.Sync(context.Background(), "chan", peer(), 0); err != nil {
		t.Fatal(err)
	}
	if offBuf.Len() != 0 {
		t.Fatalf("off mode wrote %q", offBuf.String())
	}
}

func TestSyncProgressIncrementalTotalAndLimit(t *testing.T) {
	s := mustStore(t)
	api := &fakeAPI{msgs: []*tg.Message{msg(3, "three"), msg(2, "two"), msg(1, "one")}, count: 3}
	f := &Fetcher{API: api, Store: s}
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err != nil {
		t.Fatal(err)
	}
	// Incremental: server count 4 minus 3 stored posts => total 1.
	api.msgs = append([]*tg.Message{msg(4, "four")}, api.msgs...)
	api.count = 4
	var buf bytes.Buffer
	p := progress.New(progress.Options{Mode: "plain", Out: &buf, IsTTY: false})
	f.Progress = p
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err != nil {
		t.Fatal(err)
	}
	if out := buf.String(); !strings.Contains(out, "[chan] start: 0/1") || !strings.Contains(out, "1/1 (100%)") {
		t.Fatalf("incremental progress output = %q", out)
	}

	// A limited pass uses limit as total.
	s2 := mustStore(t)
	api2 := &fakeAPI{
		msgs:  []*tg.Message{msg(3, "three"), msg(2, "two"), msg(1, "one")},
		count: 3,
	}
	var limBuf bytes.Buffer
	pLim := progress.New(progress.Options{Mode: "plain", Out: &limBuf, IsTTY: false})
	f2 := &Fetcher{API: api2, Store: s2, Progress: pLim}
	if _, err := f2.Sync(context.Background(), "chan", peer(), 2); err != nil {
		t.Fatal(err)
	}
	if out := limBuf.String(); !strings.Contains(out, "[chan] start: 0/2") || !strings.Contains(out, "2/2 (100%)") {
		t.Fatalf("limited progress output = %q", out)
	}
}

func TestRescanProgressEvent(t *testing.T) {
	s := mustStore(t)
	api := &fakeAPI{msgs: []*tg.Message{msg(3, "three"), msg(2, "two"), msg(1, "one")}, count: 3}
	f := &Fetcher{API: api, Store: s}
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err != nil {
		t.Fatal(err)
	}
	api.msgs[1].Message = "two edited"
	api.msgs = api.msgs[:2]
	var buf bytes.Buffer
	f.Progress = progress.New(progress.Options{Mode: "plain", Out: &buf, IsTTY: false})
	res, err := f.Rescan(context.Background(), "chan", peer(), 100)
	if err != nil {
		t.Fatal(err)
	}
	if res.Updated != 1 || res.Deleted != 1 {
		t.Fatalf("rescan = %+v", res)
	}
	if out := buf.String(); !strings.Contains(out, "[chan] rescan: updated=1 deleted=1") {
		t.Fatalf("rescan event missing: %q", out)
	}
	if out := buf.String(); strings.Contains(out, "rescan chan:") {
		t.Fatalf("rescan event duplicates slug: %q", out)
	}
}

func TestSyncProgressAlbumIncrementalTotalReaches100(t *testing.T) {
	s := mustStore(t)
	// Album of 2 messages + 1 single post = 3 messages total, but only 2
	// stored units (hashes). An incremental Sync with one new single must
	// report total 1, not 4-2=2.
	album2 := &tg.Message{ID: 3, GroupedID: 7, Message: "alb2", Date: 3}
	album1 := &tg.Message{ID: 2, GroupedID: 7, Message: "alb1", Date: 2}
	single := msg(1, "one")
	api := &fakeAPI{
		msgs:            []*tg.Message{album2, album1, single},
		count:           3,
		channelMessages: true,
	}
	f := &Fetcher{API: api, Store: s}
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err != nil {
		t.Fatal(err)
	}
	st, err := s.LoadState("chan")
	if err != nil {
		t.Fatal(err)
	}
	if st.Messages != 3 {
		t.Fatalf("state.Messages = %d, want 3", st.Messages)
	}
	api.msgs = append([]*tg.Message{msg(4, "four")}, api.msgs...)
	api.count = 4
	var buf bytes.Buffer
	f.Progress = progress.New(progress.Options{Mode: "plain", Out: &buf, IsTTY: false})
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "[chan] start: 0/1") || !strings.Contains(out, "1/1 (100%)") {
		t.Fatalf("album incremental progress output = %q", out)
	}
}

func TestSyncProgressLimitLargerThanChannel(t *testing.T) {
	s := mustStore(t)
	api := &fakeAPI{
		msgs:            []*tg.Message{msg(2, "two"), msg(1, "one")},
		count:           2,
		channelMessages: true,
	}
	var buf bytes.Buffer
	p := progress.New(progress.Options{Mode: "plain", Out: &buf, IsTTY: false})
	f := &Fetcher{API: api, Store: s, Progress: p}
	if _, err := f.Sync(context.Background(), "chan", peer(), 10); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "[chan] start: 0/2") || !strings.Contains(out, "2/2 (100%)") {
		t.Fatalf("limit > count progress output = %q", out)
	}
	if strings.Contains(out, "0/10") || strings.Contains(out, "2/10") {
		t.Fatalf("limit total not capped by channel count: %q", out)
	}
}

func TestSyncCachedMediaDoesNotShowBarOrCounters(t *testing.T) {
	s := mustStore(t)
	doc := &tg.Document{ID: 55, MimeType: "application/octet-stream", Size: 2 << 20, Date: 5, AccessHash: 7}
	m := &tg.Message{
		ID:      5,
		Message: "with doc",
		Date:    5,
		Media:   &tg.MessageMediaDocument{Document: doc},
	}
	api := &fakeAPI{msgs: []*tg.Message{m}, count: 1}
	dl := &fakeMediaDL{}
	f := &Fetcher{API: api, Store: s, Media: dl, WithMedia: true}
	if _, err := f.Sync(context.Background(), "chan", peer(), 0); err != nil {
		t.Fatal(err)
	}
	if dl.calls != 1 {
		t.Fatalf("first sync download calls = %d, want 1", dl.calls)
	}

	// Edit the text so a rescan re-processes the post; the media file is
	// already cached and must not flash a file bar or inflate counters.
	m.Message = "with doc edited"
	var buf bytes.Buffer
	f.Progress = progress.New(progress.Options{Mode: "bar", Out: &buf, IsTTY: true})
	res, err := f.Sync(context.Background(), "chan", peer(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if dl.calls != 1 {
		t.Fatalf("cached media re-downloaded: calls = %d", dl.calls)
	}
	if res.Media != 0 || res.Bytes != 0 {
		t.Fatalf("cached media counted: %+v", res)
	}
	if strings.Contains(buf.String(), "55.bin") {
		t.Fatalf("cached media started a file bar: %q", buf.String())
	}
	f.Progress.Close()
}

type fakeMediaDL struct {
	calls         int
	progressCalls int
	onProgress    func(done, total int64)
}

func (d *fakeMediaDL) Download(ctx context.Context, loc tg.InputFileLocationClass, path string) error {
	d.calls++
	if d.onProgress != nil {
		d.progressCalls++
		d.onProgress(4, 4)
	}
	return os.WriteFile(path, []byte("data"), 0o644)
}

func (d *fakeMediaDL) WithProgress(fn func(done, total int64)) media.Downloader {
	d.onProgress = fn
	return d
}

func TestSyncMediaProgressCounters(t *testing.T) {
	s := mustStore(t)
	doc := &tg.Document{ID: 55, MimeType: "application/octet-stream", Size: 4, Date: 5, AccessHash: 7}
	m := &tg.Message{
		ID:      5,
		Message: "with doc",
		Date:    5,
		Media:   &tg.MessageMediaDocument{Document: doc},
	}
	api := &fakeAPI{msgs: []*tg.Message{m}, count: 1}
	dl := &fakeMediaDL{}
	var buf bytes.Buffer
	p := progress.New(progress.Options{Mode: "plain", Out: &buf, IsTTY: false})
	f := &Fetcher{API: api, Store: s, Media: dl, WithMedia: true, Progress: p}
	res, err := f.Sync(context.Background(), "chan", peer(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if dl.calls != 1 || dl.progressCalls != 1 {
		t.Fatalf("media calls=%d progressCalls=%d", dl.calls, dl.progressCalls)
	}
	if res.Media != 1 || res.Bytes != 4 {
		t.Fatalf("sync result = %+v", res)
	}
	if out := buf.String(); !strings.Contains(out, "media 1, 4 B") {
		t.Fatalf("media counters missing from progress output: %q", out)
	}
}

func TestSyncRichMediaDownloadsAllAttachments(t *testing.T) {
	s := mustStore(t)
	p1 := &tg.Photo{ID: 101, Date: 1, AccessHash: 1, Sizes: []tg.PhotoSizeClass{
		&tg.PhotoSize{Type: "m", W: 100, H: 100, Size: 4},
	}}
	p2 := &tg.Photo{ID: 102, Date: 1, AccessHash: 2, Sizes: []tg.PhotoSizeClass{
		&tg.PhotoSize{Type: "x", W: 200, H: 200, Size: 4},
	}}
	doc := &tg.Document{
		ID: 103, Date: 1, AccessHash: 3, MimeType: "application/pdf", Size: 4,
		Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: "report.pdf"}},
	}
	m := &tg.Message{
		ID:      7,
		Message: "rich post",
		Date:    7,
		RichMessage: tg.RichMessage{
			Photos:    []tg.PhotoClass{p1, p2},
			Documents: []tg.DocumentClass{doc},
			Blocks: []tg.PageBlockClass{
				&tg.PageBlockParagraph{Text: &tg.TextPlain{Text: "rich post"}},
				&tg.PageBlockPhoto{PhotoID: 101},
				&tg.PageBlockPhoto{PhotoID: 102},
				&tg.PageBlockDocument{DocumentID: 103},
			},
		},
	}
	api := &fakeAPI{msgs: []*tg.Message{m}, count: 1}
	dl := &fakeMediaDL{}
	f := &Fetcher{API: api, Store: s, Media: dl, WithMedia: true}
	res, err := f.Sync(context.Background(), "chan", peer(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if dl.calls != 3 || res.Media != 3 || res.Bytes != 12 {
		t.Fatalf("sync = %+v, dl.calls = %d", res, dl.calls)
	}
	p, _, err := s.ReadPost("chan", 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Media) != 3 {
		t.Fatalf("post media = %+v, want 3", p.Media)
	}
	gotFiles := map[string]bool{}
	for _, mm := range p.Media {
		gotFiles[mm.File] = true
	}
	for _, want := range []string{"media/7/101.jpg", "media/7/102.jpg", "media/7/103.pdf"} {
		if !gotFiles[want] {
			t.Fatalf("missing media frontmatter %q: %+v", want, p.Media)
		}
		if _, err := os.Stat(filepath.Join(s.ChannelDir("chan"), want)); err != nil {
			t.Fatalf("missing downloaded file %s: %v", want, err)
		}
	}
	for _, want := range []string{
		"![photo](../media/7/101.jpg)",
		"![photo](../media/7/102.jpg)",
		"![document](../media/7/103.pdf)",
	} {
		if !strings.Contains(p.Body, want) {
			t.Fatalf("body missing %q:\n%s", want, p.Body)
		}
	}
}

func albumMsg(id int, gid int64, text string) *tg.Message {
	return &tg.Message{ID: id, GroupedID: gid, Message: text, Date: id}
}

func TestFetchAlbumMessagesStopsAtAlbumBoundary(t *testing.T) {
	m102 := albumMsg(102, 9, "c")
	m100 := albumMsg(100, 9, "a")
	msgs := []*tg.Message{m102, m100}
	for id := 99; id >= 1; id-- {
		msgs = append(msgs, msg(id, "older"))
	}
	api := &fakeAPI{msgs: msgs}
	f := &Fetcher{API: api}
	got, err := f.fetchAlbumMessages(context.Background(), peer(), []int{100, 101, 102}, []int{100, 101, 102})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != 100 || got[1].ID != 102 {
		t.Fatalf("got ids %v, want [100 102]", got)
	}
	if len(api.requests) != 1 {
		t.Fatalf("history pages = %d, want 1 (must stop at album boundary)", len(api.requests))
	}
}

func TestFetchAlbumMessagesHonorsCanceledContext(t *testing.T) {
	m102 := albumMsg(102, 9, "c")
	m100 := albumMsg(100, 9, "a")
	msgs := []*tg.Message{m102, m100}
	for id := 99; id >= 1; id-- {
		msgs = append(msgs, msg(id, "older"))
	}
	api := &fakeAPI{msgs: msgs}
	f := &Fetcher{API: api}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := f.fetchAlbumMessages(ctx, peer(), []int{100, 101, 102}, []int{100, 101, 102})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if api.calls != 0 {
		t.Fatalf("api calls = %d, want 0 on canceled context", api.calls)
	}
}

func TestFetchAlbumMessagesCapsPagination(t *testing.T) {
	var msgs []*tg.Message
	var ids []int
	for id := 10; id >= 1; id-- {
		msgs = append(msgs, albumMsg(id, 9, "m"))
		ids = append(ids, id)
	}
	// Server returns one message per page while the album spans 10 members;
	// the fetch must be bounded by the page cap instead of walking history.
	api := &fakeAPI{msgs: msgs, maxPage: 1}
	f := &Fetcher{API: api}
	got, err := f.fetchAlbumMessages(context.Background(), peer(), ids, ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(api.requests) != 5 {
		t.Fatalf("history pages = %d, want cap 5", len(api.requests))
	}
	if len(got) != 5 {
		t.Fatalf("fetched %d messages, want 5", len(got))
	}
}

func mustStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}
