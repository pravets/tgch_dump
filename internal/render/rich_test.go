package render

import (
	"strings"
	"testing"

	"github.com/gotd/td/tg"
)

func TestRichHeadingsParagraphAndFormatting(t *testing.T) {
	rm := tg.RichMessage{
		Blocks: []tg.PageBlockClass{
			&tg.PageBlockHeading1{Text: &tg.TextPlain{Text: "Title"}},
			&tg.PageBlockParagraph{Text: &tg.TextConcat{Texts: []tg.RichTextClass{
				&tg.TextPlain{Text: "Hello "},
				&tg.TextBold{Text: &tg.TextPlain{Text: "world"}},
			}}},
		},
	}
	got := Rich(rm, nil)
	if !strings.Contains(got, "# Title") || !strings.Contains(got, "Hello **world**") {
		t.Fatalf("got:\n%s", got)
	}
}

func TestRichTable(t *testing.T) {
	rm := tg.RichMessage{Blocks: []tg.PageBlockClass{
		&tg.PageBlockTable{Rows: []tg.PageTableRow{
			{Cells: []tg.PageTableCell{{Header: true, Text: &tg.TextPlain{Text: "A"}}, {Header: true, Text: &tg.TextPlain{Text: "B"}}}},
			{Cells: []tg.PageTableCell{{Text: &tg.TextPlain{Text: "1"}}, {Text: &tg.TextPlain{Text: "2"}}}},
		}},
	}}
	got := Rich(rm, nil)
	if !strings.Contains(got, "| A | B |") || !strings.Contains(got, "| 1 | 2 |") {
		t.Fatalf("got:\n%s", got)
	}
}

func TestRichUnknownBlockMarker(t *testing.T) {
	rm := tg.RichMessage{Blocks: []tg.PageBlockClass{&tg.PageBlockUnsupported{}}}
	got := Rich(rm, nil)
	if !strings.Contains(got, "<!-- unsupported rich block: pageBlockUnsupported -->") {
		t.Fatalf("got:\n%s", got)
	}
}

func TestRichMediaRef(t *testing.T) {
	rm := tg.RichMessage{
		Photos: []tg.PhotoClass{&tg.Photo{ID: 777}},
		Blocks: []tg.PageBlockClass{&tg.PageBlockPhoto{PhotoID: 777}},
	}
	ref := func(kind string, id int64) (string, bool) {
		if kind == "photo" && id == 777 {
			return "../media/10/777.jpg", true
		}
		return "", false
	}
	got := Rich(rm, ref)
	if !strings.Contains(got, "![photo](../media/10/777.jpg)") {
		t.Fatalf("got:\n%s", got)
	}
}
