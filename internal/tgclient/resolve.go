package tgclient

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/gotd/td/telegram/peers"
	"github.com/gotd/td/telegram/query"
	"github.com/gotd/td/telegram/query/dialogs"
	"github.com/gotd/td/telegram/user"
	"github.com/gotd/td/tg"
)

type Channel struct {
	ID         int64
	AccessHash int64
	Title      string
	Username   string
	Peer       peers.Channel
}

func Slug(ch Channel) string {
	if ch.Username != "" {
		return ch.Username
	}
	return "id" + strconv.FormatInt(ch.ID, 10)
}

func ParseInvite(target string) (string, bool) {
	t := strings.TrimSpace(target)
	if i := strings.Index(t, "tg://join?invite="); i >= 0 {
		u, err := url.Parse(t[i:])
		if err == nil {
			if h := u.Query().Get("invite"); h != "" {
				return h, true
			}
		}
	}
	if strings.Contains(t, "t.me/+") {
		_, hash, ok := strings.Cut(t, "t.me/+")
		if ok {
			hash = strings.TrimRight(hash, "/")
			if hash != "" {
				return hash, true
			}
		}
	}
	return "", false
}

// ParsePrivateChannelID extracts the numeric channel ID from a private
// channel link: https://t.me/c/<id>/<msg> (or t.me/c/<id>) and
// tg://privatepost?channel=<id>&post=<msg>.
func ParsePrivateChannelID(target string) (int64, bool) {
	t := strings.TrimSpace(target)
	if t == "" {
		return 0, false
	}
	if strings.HasPrefix(t, "tg://privatepost?") || strings.HasPrefix(t, "tg:privatepost?") {
		u, err := url.Parse(t)
		if err != nil {
			return 0, false
		}
		return parsePositiveID(u.Query().Get("channel"))
	}

	var path string
	if strings.HasPrefix(t, "http://") || strings.HasPrefix(t, "https://") {
		u, err := url.Parse(t)
		if err != nil {
			return 0, false
		}
		path = u.Path
	} else {
		s := t
		matched := false
		for _, p := range []string{"www.t.me/", "t.me/", "telegram.me/"} {
			if strings.HasPrefix(s, p) {
				s = "/" + strings.TrimPrefix(s, p)
				matched = true
				break
			}
		}
		if !matched {
			return 0, false
		}
		if i := strings.IndexAny(s, "?#"); i >= 0 {
			s = s[:i]
		}
		path = s
	}

	parts := strings.Split(strings.TrimRight(strings.TrimPrefix(path, "/"), "/"), "/")
	if len(parts) < 2 || len(parts) > 3 || parts[0] != "c" {
		return 0, false
	}
	return parsePositiveID(parts[1])
}

func parsePositiveID(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// privateChannelResolver is a seam over private-channel lookup so parsing and
// error handling can be tested without network access.
var privateChannelResolver = resolvePrivateChannel

func Resolve(ctx context.Context, u *user.User, target string) (Channel, error) {
	if id, ok := ParsePrivateChannelID(target); ok {
		c, err := privateChannelResolver(ctx, u, id)
		if err != nil {
			return Channel{}, fmt.Errorf("resolve %q: %w", target, err)
		}
		return c, nil
	}

	var p peers.Peer
	var err error
	if hash, ok := ParseInvite(target); ok {
		// вступает в канал: иначе история закрытого канала недоступна
		p, err = u.Peers().ImportInvite(ctx, hash)
	} else {
		if !strings.HasPrefix(target, "@") && !strings.Contains(target, "://") && !strings.HasPrefix(target, "t.me/") {
			target = "@" + target
		}
		p, err = u.Peers().Resolve(ctx, target)
	}
	if err != nil {
		return Channel{}, fmt.Errorf("resolve %q: %w", target, err)
	}
	ch, ok := p.(peers.Channel)
	if !ok {
		return Channel{}, fmt.Errorf("%q is not a channel", target)
	}
	return channelFromPeer(ch), nil
}

func channelFromPeer(ch peers.Channel) Channel {
	raw := ch.Raw()
	c := Channel{
		ID:         ch.ID(),
		AccessHash: raw.AccessHash,
		Title:      ch.VisibleName(),
		Peer:       ch,
	}
	if n, ok := ch.Username(); ok {
		c.Username = n
	}
	return c
}

// resolvePrivateChannel resolves a private channel by numeric ID. It first
// asks the peer manager (which uses a cached access hash from update state
// when available). If the hash is unknown, it scans the account dialogs for
// the channel, since channel access hashes cannot be fetched by ID alone.
func resolvePrivateChannel(ctx context.Context, u *user.User, id int64) (Channel, error) {
	if u == nil || u.Peers() == nil {
		return Channel{}, errors.New("telegram client is not started")
	}
	ch, err := u.Peers().ResolveChannelID(ctx, id)
	if err == nil {
		return channelFromPeer(ch), nil
	}
	raw, derr := findChannelInDialogs(ctx, u.API(), id)
	if derr != nil {
		return Channel{}, fmt.Errorf("channel %d: %w (dialog lookup: %v)", id, err, derr)
	}
	return channelFromPeer(u.Peers().Channel(raw)), nil
}

func findChannelInDialogs(ctx context.Context, api *tg.Client, id int64) (*tg.Channel, error) {
	if api == nil {
		return nil, errors.New("telegram API is not available")
	}
	stop := errors.New("found")
	var found *tg.Channel
	err := query.GetDialogs(api).ForEach(ctx, func(_ context.Context, e dialogs.Elem) error {
		if ch := e.Entities.Channels()[id]; ch != nil && ch.ID == id {
			found = ch
			return stop
		}
		return nil
	})
	if err != nil && !errors.Is(err, stop) {
		return nil, err
	}
	if found == nil {
		return nil, fmt.Errorf("channel %d not found in dialogs (is the account a member?)", id)
	}
	return found, nil
}
