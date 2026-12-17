package tgclient

import (
	"context"
	"errors"
	"testing"

	"github.com/gotd/td/telegram/user"
)

func TestParsePrivateChannelID(t *testing.T) {
	valid := []string{
		"https://t.me/c/123456/7",
		"http://t.me/c/123456/7",
		"t.me/c/123456/7",
		"https://t.me/c/123456/7/",
		"https://t.me/c/123456/7?single",
		"https://t.me/c/123456",
		"tg://privatepost?channel=123456&post=7",
		"tg:privatepost?channel=123456&post=7",
	}
	for _, in := range valid {
		id, ok := ParsePrivateChannelID(in)
		if !ok || id != 123456 {
			t.Errorf("ParsePrivateChannelID(%q) = %d, %v; want 123456, true", in, id, ok)
		}
	}
	invalid := []string{
		"",
		"@pravets_it",
		"https://t.me/pravets_it/7",
		"t.me/c/abc/7",
		"t.me/c/0/7",
		"t.me/c/-123/7",
		"tg://privatepost?post=7",
		"tg://privatepost?channel=abc&post=7",
		"t.me/+AbCdEf",
	}
	for _, in := range invalid {
		if id, ok := ParsePrivateChannelID(in); ok {
			t.Errorf("ParsePrivateChannelID(%q) = %d, true; want false", in, id)
		}
	}
}

func TestResolvePrivateChannelUsesSeam(t *testing.T) {
	old := privateChannelResolver
	t.Cleanup(func() { privateChannelResolver = old })

	var gotID int64
	privateChannelResolver = func(ctx context.Context, u *user.User, id int64) (Channel, error) {
		gotID = id
		return Channel{ID: id, AccessHash: 99, Title: "Private", Username: ""}, nil
	}
	ch, err := Resolve(context.Background(), nil, "https://t.me/c/123456/7")
	if err != nil {
		t.Fatal(err)
	}
	if gotID != 123456 || ch.ID != 123456 || Slug(ch) != "id123456" {
		t.Fatalf("gotID=%d ch=%+v slug=%q", gotID, ch, Slug(ch))
	}
}

func TestResolvePrivateChannelPropagatesError(t *testing.T) {
	old := privateChannelResolver
	t.Cleanup(func() { privateChannelResolver = old })

	boom := errors.New("lookup failed")
	privateChannelResolver = func(ctx context.Context, u *user.User, id int64) (Channel, error) {
		return Channel{}, boom
	}
	if _, err := Resolve(context.Background(), nil, "tg://privatepost?channel=777&post=1"); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want wrapped boom", err)
	}
}
