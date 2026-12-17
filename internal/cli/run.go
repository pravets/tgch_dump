package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gotd/td/telegram/downloader"
	"github.com/gotd/td/tg"

	"github.com/pravets/tgch_dump/internal/fetch"
	"github.com/pravets/tgch_dump/internal/media"
	"github.com/pravets/tgch_dump/internal/progress"
	"github.com/pravets/tgch_dump/internal/store"
	"github.com/pravets/tgch_dump/internal/tgclient"
)

func Run(cfg Config) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	if cfg.Command == "login" {
		if cfg.SessionDir == "" {
			return fmt.Errorf("--session or --out is required for login")
		}
		u, err := tgclient.Open(ctx, tgclient.Options{
			AppID: cfg.AppID, AppHash: cfg.AppHash, SessionDir: cfg.SessionDir,
			Phone: cfg.Phone, Password: cfg.Password, Login: true,
			ProxyAddr: cfg.ProxyAddr, ProxySecret: cfg.ProxySecret,
		})
		if err != nil {
			return err
		}
		defer u.Close()
		fmt.Fprintln(os.Stderr, "logged in as", u.Self().Username)
		return nil
	}

	st, err := store.Open(cfg.Out)
	if err != nil {
		return err
	}

	if cfg.Command == "verify" {
		rc := 0
		for _, ch := range cfg.Channels {
			if _, ok := tgclient.ParseInvite(ch); ok {
				return fmt.Errorf("verify: %q is an invite link; verify works offline and accepts only @username, t.me/<username>, slug, or id<ID>", ch)
			}
			if _, ok := tgclient.ParsePrivateChannelID(ch); ok {
				return fmt.Errorf("verify: %q is a private channel link; verify works offline and accepts only @username, t.me/<username>, slug, or id<ID> (use id<ID> matching the archive directory)", ch)
			}
			slug := slugOf(ch)
			problems := Verify(st, slug)
			if len(problems) == 0 {
				fmt.Printf("%s: ok\n", slug)
				continue
			}
			rc = 1
			for _, p := range problems {
				fmt.Printf("%s: %s\n", slug, p)
			}
		}
		if rc != 0 {
			return fmt.Errorf("archive has problems")
		}
		return nil
	}

	prog := progress.New(progress.Options{Mode: cfg.Progress})
	defer prog.Close()

	disp := tg.NewUpdateDispatcher()
	u, err := tgclient.Open(ctx, tgclient.Options{
		AppID: cfg.AppID, AppHash: cfg.AppHash, SessionDir: cfg.SessionDir,
		Phone: cfg.Phone, Password: cfg.Password, Handler: disp,
		ProxyAddr: cfg.ProxyAddr, ProxySecret: cfg.ProxySecret,
	})
	if err != nil {
		return err
	}
	defer u.Close()

	fetcher := &fetch.Fetcher{
		API:          u.API(),
		Store:        st,
		Media:        media.GotdDownloader{DL: downloader.NewDownloader(), API: u.API()},
		WithMedia:    cfg.Media,
		RescanWindow: cfg.Rescan,
		Progress:     prog,
	}

	type resolved struct {
		ch   tgclient.Channel
		slug string
	}
	var targets []resolved
	for _, target := range cfg.Channels {
		ch, err := tgclient.Resolve(ctx, u, target)
		if err != nil {
			return err
		}
		slug := tgclient.Slug(ch)
		targets = append(targets, resolved{ch, slug})
		// Persist channel metadata (id/access_hash/username/title) on first
		// sight; existing values are preserved on later runs.
		cs, err := st.LoadState(slug)
		if err != nil {
			return err
		}
		if err := checkChannelIdentity(&cs, ch); err != nil {
			return fmt.Errorf("%s: %w", slug, err)
		}
		if applyChannelMeta(&cs, ch) {
			if err := st.SaveState(slug, cs); err != nil {
				return err
			}
		}
	}

	if cfg.Command == "dump" {
		for _, t := range targets {
			res, err := fetcher.Sync(ctx, t.slug, t.ch.Peer.InputPeer(), cfg.Limit)
			if err != nil {
				return fmt.Errorf("%s: %w", t.slug, err)
			}
			fmt.Printf("%s: added=%d updated=%d deleted=%d\n", t.slug, res.Added, res.Updated, res.Deleted)
		}
		return nil
	}

	if cfg.Command == "daemon" {
		d := &fetch.Daemon{
			Fetcher:  fetcher,
			Watched:  map[int64]fetch.Watched{},
			Interval: time.Duration(cfg.Interval) * time.Second,
		}
		for _, t := range targets {
			d.Watched[t.ch.ID] = fetch.Watched{Slug: t.slug, ChannelID: t.ch.ID, Peer: t.ch.Peer.InputPeer()}
		}
		// Buffer live updates while the initial backfill runs so nothing
		// arriving during Sync is lost or advances the watermark early.
		d.BeginInitialSync()
		d.RegisterHandlers(&disp)
		for _, t := range targets {
			res, err := fetcher.Sync(ctx, t.slug, t.ch.Peer.InputPeer(), 0)
			if err != nil {
				return err
			}
			fmt.Printf("%s: initial added=%d updated=%d deleted=%d\n", t.slug, res.Added, res.Updated, res.Deleted)
		}
		if err := d.EndInitialSync(ctx); err != nil {
			return err
		}
		go d.RunRescanLoop(ctx, cfg.Rescan)
		return u.Wait(ctx)
	}
	return fmt.Errorf("unhandled command %s", cfg.Command)
}

// checkChannelIdentity refuses to mix archives when a username now resolves to
// a different channel than the one recorded in the slug's state. It never
// mutates state; the caller must abort before writing anything.
func checkChannelIdentity(st *store.State, ch tgclient.Channel) error {
	if st == nil || st.ChannelID == 0 || ch.ID == 0 || st.ChannelID == ch.ID {
		return nil
	}
	return fmt.Errorf("channel identity mismatch: archive state belongs to channel id %d, but target resolved to channel id %d; refusing to mix archives (use a different --out or archive path)", st.ChannelID, ch.ID)
}

// applyChannelMeta fills channel identity fields in state when they are still
// zero/empty, leaving previously stored values untouched. It reports whether
// state changed.
func applyChannelMeta(st *store.State, ch tgclient.Channel) bool {
	changed := false
	if st.ChannelID == 0 && ch.ID != 0 {
		st.ChannelID = ch.ID
		changed = true
	}
	if st.AccessHash == 0 && ch.AccessHash != 0 {
		st.AccessHash = ch.AccessHash
		changed = true
	}
	if st.Username == "" && ch.Username != "" {
		st.Username = ch.Username
		changed = true
	}
	if st.Title == "" && ch.Title != "" {
		st.Title = ch.Title
		changed = true
	}
	return changed
}

func slugOf(s string) string {
	// verify принимает slug (username) без резолва в сеть
	trimmed := s
	for _, p := range []string{"@", "https://t.me/", "t.me/"} {
		if len(trimmed) > len(p) && trimmed[:len(p)] == p {
			trimmed = trimmed[len(p):]
		}
	}
	return trimmed
}
