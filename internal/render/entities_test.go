package render

import (
	"testing"

	"github.com/gotd/td/tg"
)

func TestEntitiesBoldQuery(t *testing.T) {
	// "привет мир": "мир" = utf16 offsets 7..10
	ents := []tg.MessageEntityClass{&tg.MessageEntityBold{Offset: 7, Length: 3}}
	got := Entities("привет мир", ents)
	if got != "привет **мир**" {
		t.Fatalf("got %q", got)
	}
}

func TestEntitiesEmojiUTF16(t *testing.T) {
	// "🔥 ок": emoji = 2 UTF-16 units, space=1 => "ок" at offset 3, len 2
	ents := []tg.MessageEntityClass{&tg.MessageEntityItalic{Offset: 3, Length: 2}}
	got := Entities("🔥 ок", ents)
	if got != "🔥 _ок_" {
		t.Fatalf("got %q", got)
	}
}

func TestEntitiesTextURL(t *testing.T) {
	ents := []tg.MessageEntityClass{&tg.MessageEntityTextURL{Offset: 0, Length: 4, URL: "https://x.y"}}
	got := Entities("site", ents)
	if got != "[site](https://x.y)" {
		t.Fatalf("got %q", got)
	}
}

func TestEntitiesNestedBoldItalic(t *testing.T) {
	// Adjacent entities: bold on "abc", italic on "xyz".
	ents := []tg.MessageEntityClass{
		&tg.MessageEntityBold{Offset: 0, Length: 3},
		&tg.MessageEntityItalic{Offset: 3, Length: 3},
	}
	got := Entities("abcxyz", ents)
	if got != "**abc**_xyz_" {
		t.Fatalf("got %q", got)
	}
}
