package render

import (
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/gotd/td/tg"
)

type marker struct {
	pos   int // byte offset
	order int // 0 = line prefix, 1 = close, 2 = open
	start int // entity start byte offset (for close ordering)
	end   int // entity end byte offset (for open ordering)
	seq   int // entity input order (tie breaker)
	text  string
}

// Entities renders Telegram message text with classic entities into Markdown.
// Telegram entity offsets/lengths are in UTF-16 code units.
func Entities(text string, entities []tg.MessageEntityClass) string {
	if len(entities) == 0 {
		return text
	}

	// Map UTF-16 code-unit offsets to byte offsets in text.
	u16 := utf16.Encode([]rune(text))
	u16ToByte := make([]int, len(u16)+1)
	units := 0
	for i, r := range text {
		n := 1
		if r > 0xFFFF {
			n = 2
		}
		for k := 0; k < n; k++ {
			u16ToByte[units+k] = i
		}
		units += n
	}
	u16ToByte[units] = len(text)

	var markers []marker
	for seq, e := range entities {
		off, ln := entityRange(e)
		if off < 0 || ln <= 0 || off+ln > len(u16) {
			continue
		}
		startB, endB := u16ToByte[off], u16ToByte[off+ln]
		open, close := entityMarkup(e)
		if open != "" {
			markers = append(markers, marker{pos: startB, order: 2, start: startB, end: endB, seq: seq, text: open})
		}
		if close != "" {
			markers = append(markers, marker{pos: endB, order: 1, start: startB, end: endB, seq: seq, text: close})
		}
		if _, ok := e.(*tg.MessageEntityBlockquote); ok {
			// Keep every line of a multi-paragraph quote quoted, including
			// blank lines (">" alone on an empty line).
			for i := startB; i < endB; i++ {
				if text[i] != '\n' || i+1 >= endB {
					continue
				}
				prefix := "> "
				if text[i+1] == '\n' {
					prefix = ">"
				}
				markers = append(markers, marker{pos: i + 1, order: 0, start: startB, end: endB, seq: seq, text: prefix})
			}
		}
	}
	if len(markers) == 0 {
		return text
	}
	sort.SliceStable(markers, func(i, j int) bool {
		a, b := markers[i], markers[j]
		if a.pos != b.pos {
			return a.pos < b.pos
		}
		if a.order != b.order {
			return a.order < b.order
		}
		switch a.order {
		case 2: // opens: outer (larger end) first, then input order
			if a.end != b.end {
				return a.end > b.end
			}
			return a.seq < b.seq
		case 1: // closes: inner (larger start) first, then reverse input order
			if a.start != b.start {
				return a.start > b.start
			}
			return a.seq > b.seq
		default:
			return a.seq < b.seq
		}
	})

	var b strings.Builder
	pos := 0
	mi := 0
	for pos <= len(text) {
		for mi < len(markers) && markers[mi].pos == pos {
			b.WriteString(markers[mi].text)
			mi++
		}
		if pos == len(text) {
			break
		}
		b.WriteByte(text[pos])
		pos++
	}
	return b.String()
}

func entityRange(e tg.MessageEntityClass) (int, int) {
	switch v := e.(type) {
	case *tg.MessageEntityBold:
		return v.Offset, v.Length
	case *tg.MessageEntityItalic:
		return v.Offset, v.Length
	case *tg.MessageEntityUnderline:
		return v.Offset, v.Length
	case *tg.MessageEntityStrike:
		return v.Offset, v.Length
	case *tg.MessageEntityCode:
		return v.Offset, v.Length
	case *tg.MessageEntityPre:
		return v.Offset, v.Length
	case *tg.MessageEntitySpoiler:
		return v.Offset, v.Length
	case *tg.MessageEntityTextURL:
		return v.Offset, v.Length
	case *tg.MessageEntityCustomEmoji:
		return v.Offset, v.Length
	case *tg.MessageEntityBlockquote:
		return v.Offset, v.Length
	case *tg.MessageEntityMention:
		return v.Offset, v.Length
	case *tg.MessageEntityMentionName:
		return v.Offset, v.Length
	default:
		return 0, 0
	}
}

func entityMarkup(e tg.MessageEntityClass) (open, close string) {
	switch v := e.(type) {
	case *tg.MessageEntityBold:
		return "**", "**"
	case *tg.MessageEntityItalic:
		return "_", "_"
	case *tg.MessageEntityUnderline:
		return "<u>", "</u>"
	case *tg.MessageEntityStrike:
		return "~~", "~~"
	case *tg.MessageEntityCode:
		return "`", "`"
	case *tg.MessageEntityPre:
		return "```" + v.Language + "\n", "\n```"
	case *tg.MessageEntitySpoiler:
		return "||", "||"
	case *tg.MessageEntityTextURL:
		return "[", "](" + v.URL + ")"
	case *tg.MessageEntityCustomEmoji:
		return "", " <!-- custom_emoji document_id=" + strconv.FormatInt(v.DocumentID, 10) + " -->"
	case *tg.MessageEntityBlockquote:
		return "\n> ", "\n"
	case *tg.MessageEntityMention, *tg.MessageEntityMentionName:
		// Mention text already contains the display form (@username / name);
		// keep it as-is without adding markup.
		return "", ""
	default:
		return "", ""
	}
}
