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

func TestRichCheckboxUncheckedAndChecked(t *testing.T) {
	rm := tg.RichMessage{Blocks: []tg.PageBlockClass{
		&tg.PageBlockList{Items: []tg.PageListItemClass{
			&tg.PageListItemText{Checkbox: true, Checked: false, Text: &tg.TextPlain{Text: "todo"}},
			&tg.PageListItemText{Checkbox: true, Checked: true, Text: &tg.TextPlain{Text: "done"}},
			&tg.PageListItemText{Checkbox: false, Text: &tg.TextPlain{Text: "plain"}},
		}},
	}}
	got := Rich(rm, nil)
	want := "- [ ] todo\n- [x] done\n- plain"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRichOrderedListUsesNum(t *testing.T) {
	rm := tg.RichMessage{Blocks: []tg.PageBlockClass{
		&tg.PageBlockOrderedList{Items: []tg.PageListOrderedItemClass{
			&tg.PageListOrderedItemText{Num: "5", Text: &tg.TextPlain{Text: "five"}},
			&tg.PageListOrderedItemText{Text: &tg.TextPlain{Text: "fallback"}},
		}},
	}}
	got := Rich(rm, nil)
	want := "5. five\n2. fallback"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRichEmbedPostIncludesBlocksAndCaption(t *testing.T) {
	rm := tg.RichMessage{Blocks: []tg.PageBlockClass{
		&tg.PageBlockEmbedPost{
			URL:    "https://example.com/post",
			Author: "Alice",
			Date:   1700000000,
			Blocks: []tg.PageBlockClass{
				&tg.PageBlockParagraph{Text: &tg.TextPlain{Text: "embedded paragraph"}},
			},
			Caption: tg.PageCaption{Text: &tg.TextPlain{Text: "embedded caption"}},
		},
	}}
	got := Rich(rm, nil)
	for _, want := range []string{"Alice", "https://example.com/post", "embedded paragraph", "embedded caption"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
}

func TestRichEmbedPostQuotesMultilineCaption(t *testing.T) {
	rm := tg.RichMessage{Blocks: []tg.PageBlockClass{
		&tg.PageBlockEmbedPost{
			URL:     "https://example.com/post",
			Author:  "Alice",
			Date:    1700000000,
			Caption: tg.PageCaption{Text: &tg.TextPlain{Text: "line one\nline two"}},
		},
	}}
	got := Rich(rm, nil)
	want := "> _— line one\n> line two_"
	if !strings.Contains(got, want) {
		t.Fatalf("multi-line embed caption not quoted line-by-line:\n%s", got)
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
