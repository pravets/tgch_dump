package tgclient

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/gotd/td/telegram/peers"
	"github.com/gotd/td/telegram/user"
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

func Resolve(ctx context.Context, u *user.User, target string) (Channel, error) {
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
	return c, nil
}
