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

func TestEntitiesIdenticalRangeNestedCloseLIFO(t *testing.T) {
	ents := []tg.MessageEntityClass{
		&tg.MessageEntityBold{Offset: 0, Length: 3},
		&tg.MessageEntityItalic{Offset: 0, Length: 3},
	}
	got := Entities("abc", ents)
	if got != "**_abc_**" {
		t.Fatalf("got %q, want %q", got, "**_abc_**")
	}
}

func TestEntitiesNestedRangeCloseLIFO(t *testing.T) {
	// Outer bold 0..6, inner italic 0..3.
	ents := []tg.MessageEntityClass{
		&tg.MessageEntityBold{Offset: 0, Length: 6},
		&tg.MessageEntityItalic{Offset: 0, Length: 3},
	}
	got := Entities("abcdef", ents)
	if got != "**_abc_def**" {
		t.Fatalf("got %q, want %q", got, "**_abc_def**")
	}

	// Outer bold 0..6, inner italic 2..6: closes at the same end must be
	// emitted inner-first (_ then **).
	ents = []tg.MessageEntityClass{
		&tg.MessageEntityBold{Offset: 0, Length: 6},
		&tg.MessageEntityItalic{Offset: 2, Length: 4},
	}
	got = Entities("abcdef", ents)
	if got != "**ab_cdef_**" {
		t.Fatalf("got %q, want %q", got, "**ab_cdef_**")
	}
}

func TestEntitiesBlockquoteMultilinePrefixesEveryLine(t *testing.T) {
	ents := []tg.MessageEntityClass{
		&tg.MessageEntityBlockquote{Offset: 0, Length: 13},
	}
	got := Entities("first\n\nsecond", ents)
	want := "\n> first\n>\n> second\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestEntitiesBlockquoteCloseAfterLinePrefix(t *testing.T) {
	// Bold ends exactly at a newline inside a blockquote: the quote line
	// prefix must be emitted before the close marker, otherwise the next
	// line loses its "> " prefix.
	text := "first\nsecond"
	ents := []tg.MessageEntityClass{
		&tg.MessageEntityBlockquote{Offset: 0, Length: 12},
		&tg.MessageEntityBold{Offset: 0, Length: 6},
	}
	got := Entities(text, ents)
	want := "\n> **first\n> **second\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestEntitiesMarkupTable(t *testing.T) {
	tests := []struct {
		name     string
		text     string
		entities []tg.MessageEntityClass
		want     string
	}{
		{
			name:     "underline",
			text:     "abc",
			entities: []tg.MessageEntityClass{&tg.MessageEntityUnderline{Offset: 0, Length: 3}},
			want:     "<u>abc</u>",
		},
		{
			name:     "strike",
			text:     "abc",
			entities: []tg.MessageEntityClass{&tg.MessageEntityStrike{Offset: 0, Length: 3}},
			want:     "~~abc~~",
		},
		{
			name:     "code",
			text:     "abc",
			entities: []tg.MessageEntityClass{&tg.MessageEntityCode{Offset: 0, Length: 3}},
			want:     "`abc`",
		},
		{
			name:     "pre with language",
			text:     "abc",
			entities: []tg.MessageEntityClass{&tg.MessageEntityPre{Offset: 0, Length: 3, Language: "go"}},
			want:     "```go\nabc\n```",
		},
		{
			name:     "spoiler",
			text:     "abc",
			entities: []tg.MessageEntityClass{&tg.MessageEntitySpoiler{Offset: 0, Length: 3}},
			want:     "||abc||",
		},
		{
			name:     "custom emoji",
			text:     "😀",
			entities: []tg.MessageEntityClass{&tg.MessageEntityCustomEmoji{Offset: 0, Length: 2, DocumentID: 123}},
			want:     "😀 <!-- custom_emoji document_id=123 -->",
		},
		{
			name:     "blockquote",
			text:     "abc",
			entities: []tg.MessageEntityClass{&tg.MessageEntityBlockquote{Offset: 0, Length: 3}},
			want:     "\n> abc\n",
		},
		{
			name:     "mention pass-through",
			text:     "hi @bob",
			entities: []tg.MessageEntityClass{&tg.MessageEntityMention{Offset: 3, Length: 4}},
			want:     "hi @bob",
		},
		{
			name:     "mention name pass-through",
			text:     "Bob",
			entities: []tg.MessageEntityClass{&tg.MessageEntityMentionName{Offset: 0, Length: 3, UserID: 42}},
			want:     "Bob",
		},
		{
			name: "mention with bold",
			text: "hi @bob",
			entities: []tg.MessageEntityClass{
				&tg.MessageEntityBold{Offset: 0, Length: 2},
				&tg.MessageEntityMention{Offset: 3, Length: 4},
			},
			want: "**hi** @bob",
		},
		{
			name:     "negative offset ignored",
			text:     "abc",
			entities: []tg.MessageEntityClass{&tg.MessageEntityBold{Offset: -1, Length: 2}},
			want:     "abc",
		},
		{
			name:     "zero length ignored",
			text:     "abc",
			entities: []tg.MessageEntityClass{&tg.MessageEntityBold{Offset: 0, Length: 0}},
			want:     "abc",
		},
		{
			name:     "past end ignored",
			text:     "abc",
			entities: []tg.MessageEntityClass{&tg.MessageEntityBold{Offset: 2, Length: 5}},
			want:     "abc",
		},
		{
			name:     "start past end ignored",
			text:     "abc",
			entities: []tg.MessageEntityClass{&tg.MessageEntityBold{Offset: 10, Length: 1}},
			want:     "abc",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Entities(tt.text, tt.entities)
			if got != tt.want {
				t.Fatalf("Entities(%q, %#v) = %q, want %q", tt.text, tt.entities, got, tt.want)
			}
		})
	}
}
