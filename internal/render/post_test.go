package render

import (
	"strings"
	"testing"

	"github.com/gotd/td/tg"
)

func TestBuildPostAlbumAndMeta(t *testing.T) {
	msgs := []*tg.Message{
		{ID: 10, Date: 1700000000, Message: "first", Views: 5, Forwards: 2,
			Reactions: tg.MessageReactions{Results: []tg.ReactionCount{
				{Reaction: &tg.ReactionEmoji{Emoticon: "🔥"}, Count: 3},
			}},
			GroupedID: 555},
		{ID: 11, Date: 1700000001, Message: "second", GroupedID: 555},
	}
	media := map[int64][]MediaFile{10: {{FileID: 100, Kind: "photo", Rel: "../media/10/100.jpg"}}}
	p := BuildPost("pravets_it", msgs, media, nil)
	if p.ID != 10 || len(p.AlbumIDs) != 2 || p.AlbumIDs[0] != 10 || p.AlbumIDs[1] != 11 {
		t.Fatalf("bad ids: %+v", p)
	}
	if p.Views != 5 || len(p.Reactions) != 1 || p.Reactions[0].Emoji != "🔥" || p.Reactions[0].Count != 3 {
		t.Fatalf("bad meta: %+v", p)
	}
	if !strings.Contains(p.Body, "first") || !strings.Contains(p.Body, "second") || !strings.Contains(p.Body, "![photo](../media/10/100.jpg)") {
		t.Fatalf("bad body:\n%s", p.Body)
	}
	if p.Date.Unix() != 1700000000 {
		t.Fatalf("bad date: %v", p.Date)
	}
}

func TestBuildPostRich(t *testing.T) {
	m := &tg.Message{ID: 1, Date: 1700000000, RichMessage: tg.RichMessage{Blocks: []tg.PageBlockClass{
		&tg.PageBlockHeading1{Text: &tg.TextPlain{Text: "R"}},
	}}}
	p := BuildPost("ch", []*tg.Message{m}, nil, nil)
	if !strings.Contains(p.Body, "# R") {
		t.Fatalf("rich body missing: %s", p.Body)
	}
}
