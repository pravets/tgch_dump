package render

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gotd/td/tg"
)

type MediaRef func(kind string, id int64) (rel string, ok bool)

func Rich(rm tg.RichMessage, ref MediaRef) string {
	var parts []string
	for _, b := range rm.Blocks {
		parts = append(parts, block(b, ref))
	}
	return strings.TrimRight(strings.Join(parts, "\n\n"), "\n")
}

func RichText(rt tg.RichTextClass) string {
	switch v := rt.(type) {
	case nil:
		return ""
	case *tg.TextEmpty:
		return ""
	case *tg.TextPlain:
		return escapeMD(v.Text)
	case *tg.TextBold:
		return "**" + RichText(v.Text) + "**"
	case *tg.TextItalic:
		return "_" + RichText(v.Text) + "_"
	case *tg.TextUnderline:
		return "<u>" + RichText(v.Text) + "</u>"
	case *tg.TextStrike:
		return "~~" + RichText(v.Text) + "~~"
	case *tg.TextFixed:
		return "`" + RichText(v.Text) + "`"
	case *tg.TextURL:
		return "[" + RichText(v.Text) + "](" + v.URL + ")"
	case *tg.TextEmail:
		return "[" + RichText(v.Text) + "](mailto:" + v.Email + ")"
	case *tg.TextConcat:
		var b strings.Builder
		for _, t := range v.Texts {
			b.WriteString(RichText(t))
		}
		return b.String()
	case *tg.TextSubscript:
		return "~" + RichText(v.Text) + "~"
	case *tg.TextSuperscript:
		return "^" + RichText(v.Text) + "^"
	case *tg.TextMarked:
		return "==" + RichText(v.Text) + "=="
	case *tg.TextPhone:
		return RichText(v.Text)
	case *tg.TextImage:
		return fmt.Sprintf("<!-- rich text image document_id=%d -->", v.DocumentID)
	case *tg.TextAnchor:
		return RichText(v.Text)
	case *tg.TextMath:
		return "$" + v.Source + "$"
	default:
		return fmt.Sprintf("<!-- unsupported rich text: %s -->", tlName(rt))
	}
}

func escapeMD(s string) string { return s } // тексты rich уже структурированы, не экранируем лишнее

func block(b tg.PageBlockClass, ref MediaRef) string {
	switch v := b.(type) {
	case nil:
		return ""
	case *tg.PageBlockParagraph:
		return RichText(v.Text)
	case *tg.PageBlockKicker:
		return "*" + RichText(v.Text) + "*"
	case *tg.PageBlockTitle, *tg.PageBlockHeader:
		return "# " + RichText(textOfBlock(b))
	case *tg.PageBlockSubtitle, *tg.PageBlockSubheader:
		return "## " + RichText(textOfBlock(b))
	case *tg.PageBlockHeading1:
		return "# " + RichText(v.Text)
	case *tg.PageBlockHeading2:
		return "## " + RichText(v.Text)
	case *tg.PageBlockHeading3:
		return "### " + RichText(v.Text)
	case *tg.PageBlockHeading4:
		return "#### " + RichText(v.Text)
	case *tg.PageBlockHeading5:
		return "##### " + RichText(v.Text)
	case *tg.PageBlockHeading6:
		return "###### " + RichText(v.Text)
	case *tg.PageBlockPreformatted:
		return "```" + v.Language + "\n" + RichText(v.Text) + "\n```"
	case *tg.PageBlockFooter:
		return "---\n" + RichText(v.Text)
	case *tg.PageBlockAuthorDate:
		return fmt.Sprintf("_%s — %s_", RichText(v.Author), time.Unix(int64(v.PublishedDate), 0).UTC().Format("2006-01-02"))
	case *tg.PageBlockDivider:
		return "---"
	case *tg.PageBlockAnchor:
		return fmt.Sprintf("<a id=%q></a>", v.Name)
	case *tg.PageBlockList:
		var lines []string
		for _, it := range v.Items {
			lines = append(lines, "- "+listItem(it, ref))
		}
		return strings.Join(lines, "\n")
	case *tg.PageBlockOrderedList:
		var lines []string
		for i, it := range v.Items {
			num := strings.TrimSpace(orderedItemNum(it))
			if num == "" || num == "0" {
				num = strconv.Itoa(i + 1)
			}
			lines = append(lines, num+". "+orderedItem(it, ref))
		}
		return strings.Join(lines, "\n")
	case *tg.PageBlockBlockquote:
		return quote(RichText(v.Text), RichText(v.Caption))
	case *tg.PageBlockPullquote:
		return quote(RichText(v.Text), RichText(v.Caption))
	case *tg.PageBlockBlockquoteBlocks:
		var inner []string
		for _, child := range v.Blocks {
			inner = append(inner, block(child, ref))
		}
		return quote(strings.Join(inner, "\n\n"), RichText(v.Caption))
	case *tg.PageBlockDetails:
		var inner []string
		for _, child := range v.Blocks {
			inner = append(inner, block(child, ref))
		}
		return "<details>\n<summary>" + RichText(v.Title) + "</summary>\n\n" + strings.Join(inner, "\n\n") + "\n</details>"
	case *tg.PageBlockTable:
		return richTable(v)
	case *tg.PageBlockPhoto:
		line := mediaLine("photo", v.PhotoID, ref, captionText(v.Caption))
		if v.URL != "" {
			line += "\n<" + v.URL + ">"
		}
		return line
	case *tg.PageBlockVideo:
		return mediaLine("video", v.VideoID, ref, captionText(v.Caption))
	case *tg.PageBlockDocument:
		return mediaLine("document", v.DocumentID, ref, captionText(v.Caption))
	case *tg.PageBlockAudio:
		return mediaLine("audio", v.AudioID, ref, captionText(v.Caption))
	case *tg.PageBlockCollage:
		return mediaGroup(v.Items, v.Caption, ref)
	case *tg.PageBlockSlideshow:
		return mediaGroup(v.Items, v.Caption, ref)
	case *tg.PageBlockCover:
		return block(v.Cover, ref)
	case *tg.PageBlockEmbed:
		if v.URL != "" {
			return "<" + v.URL + ">"
		}
		return "<!-- rich embed -->"
	case *tg.PageBlockEmbedPost:
		var sections []string
		sections = append(sections,
			"> "+v.Author+", "+time.Unix(int64(v.Date), 0).UTC().Format("2006-01-02"),
			"> <"+v.URL+">",
		)
		for _, child := range v.Blocks {
			if s := block(child, ref); s != "" {
				sections = append(sections, quoteLines(s))
			}
		}
		if c := captionText(v.Caption); c != "" {
			sections = append(sections, quoteLines("_— "+c+"_"))
		}
		return strings.Join(sections, "\n>\n")
	case *tg.PageBlockChannel:
		return fmt.Sprintf("<!-- channel block: %s -->", tlName(v.Channel))
	case *tg.PageBlockRelatedArticles:
		var lines []string
		lines = append(lines, "**"+RichText(v.Title)+"**")
		for _, a := range v.Articles {
			lines = append(lines, fmt.Sprintf("- [%s](%s) — %s", a.Title, a.URL, a.Description))
		}
		return strings.Join(lines, "\n")
	case *tg.PageBlockMap:
		return fmt.Sprintf("<!-- map zoom=%d -->", v.Zoom)
	case *tg.PageBlockMath:
		return "$$" + v.Source + "$$"
	case *tg.PageBlockThinking:
		return "> " + RichText(v.Text)
	case *tg.PageBlockUnsupported:
		return "<!-- unsupported rich block: pageBlockUnsupported -->"
	default:
		return fmt.Sprintf("<!-- unsupported rich block: %s -->", tlName(b))
	}
}

func textOfBlock(b tg.PageBlockClass) tg.RichTextClass {
	switch v := b.(type) {
	case *tg.PageBlockTitle:
		return v.Text
	case *tg.PageBlockHeader:
		return v.Text
	case *tg.PageBlockSubtitle:
		return v.Text
	case *tg.PageBlockSubheader:
		return v.Text
	}
	return nil
}

func quote(text string, caption string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		lines[i] = "> " + l
	}
	out := strings.Join(lines, "\n")
	if caption != "" {
		out += "\n>\n> _— " + caption + "_"
	}
	return out
}

func captionText(c tg.PageCaption) string {
	t := RichText(c.Text)
	if cr := RichText(c.Credit); cr != "" {
		t += " (" + cr + ")"
	}
	return t
}

func mediaLine(kind string, id int64, ref MediaRef, caption string) string {
	var b strings.Builder
	if ref != nil {
		if rel, ok := ref(kind, id); ok {
			b.WriteString(fmt.Sprintf("![%s](%s)", kind, rel))
		} else {
			b.WriteString(fmt.Sprintf("<!-- missing %s %d -->", kind, id))
		}
	} else {
		b.WriteString(fmt.Sprintf("<!-- %s %d -->", kind, id))
	}
	if caption != "" {
		b.WriteString("\n" + caption)
	}
	return b.String()
}

func mediaGroup(items []tg.PageBlockClass, caption tg.PageCaption, ref MediaRef) string {
	var parts []string
	for _, it := range items {
		parts = append(parts, block(it, ref))
	}
	if c := captionText(caption); c != "" {
		parts = append(parts, c)
	}
	return strings.Join(parts, "\n")
}

func listItem(it tg.PageListItemClass, ref MediaRef) string {
	switch v := it.(type) {
	case *tg.PageListItemText:
		return checkbox(v.Checkbox, v.Checked, RichText(v.Text))
	case *tg.PageListItemBlocks:
		var parts []string
		for _, b := range v.Blocks {
			parts = append(parts, block(b, ref))
		}
		return checkbox(v.Checkbox, v.Checked, strings.Join(parts, " "))
	}
	return ""
}

func orderedItemNum(it tg.PageListOrderedItemClass) string {
	switch v := it.(type) {
	case *tg.PageListOrderedItemText:
		return v.Num
	case *tg.PageListOrderedItemBlocks:
		return v.Num
	}
	return ""
}

func orderedItem(it tg.PageListOrderedItemClass, ref MediaRef) string {
	switch v := it.(type) {
	case *tg.PageListOrderedItemText:
		return checkbox(v.Checkbox, v.Checked, RichText(v.Text))
	case *tg.PageListOrderedItemBlocks:
		var parts []string
		for _, b := range v.Blocks {
			parts = append(parts, block(b, ref))
		}
		return checkbox(v.Checkbox, v.Checked, strings.Join(parts, " "))
	}
	return ""
}

func checkbox(isCheckbox, checked bool, text string) string {
	if !isCheckbox {
		return text
	}
	if checked {
		return "[x] " + text
	}
	return "[ ] " + text
}

func quoteLines(text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if l == "" {
			lines[i] = ">"
		} else {
			lines[i] = "> " + l
		}
	}
	return strings.Join(lines, "\n")
}

func richTable(t *tg.PageBlockTable) string {
	var b strings.Builder
	if t.Title != nil {
		if s := RichText(t.Title); s != "" {
			b.WriteString("**" + s + "**\n\n")
		}
	}
	for ri, row := range t.Rows {
		b.WriteString("|")
		for _, c := range row.Cells {
			text := strings.ReplaceAll(RichText(c.Text), "|", "\\|")
			b.WriteString(" " + text + " |")
		}
		b.WriteString("\n")
		if ri == 0 {
			b.WriteString("|")
			for range row.Cells {
				b.WriteString(" --- |")
			}
			b.WriteString("\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func tlName(v any) string {
	if n, ok := v.(interface{ TypeName() string }); ok {
		return n.TypeName()
	}
	return fmt.Sprintf("%T", v)
}
