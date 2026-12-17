package render

import (
	"strconv"
	"strings"
	"time"

	"github.com/gotd/td/tg"

	"github.com/pravets/tgch_dump/internal/model"
)

type MediaFile struct {
	FileID int64
	Kind   string
	Rel    string
	MIME   string
	Size   int64
}

func Reactions(m *tg.Message) []model.Reaction {
	if m == nil || len(m.Reactions.Results) == 0 {
		return nil
	}
	var out []model.Reaction
	for _, r := range m.Reactions.Results {
		var emoji string
		switch v := r.Reaction.(type) {
		case *tg.ReactionEmoji:
			emoji = v.Emoticon
		case *tg.ReactionCustomEmoji:
			emoji = "custom:" + strconv.FormatInt(v.DocumentID, 10)
		case *tg.ReactionPaid:
			emoji = "⭐"
		default:
			continue
		}
		out = append(out, model.Reaction{Emoji: emoji, Count: r.Count})
	}
	return out
}

func BuildPost(source string, msgs []*tg.Message, media map[int64][]MediaFile, ref MediaRef) model.Post {
	var p model.Post
	if len(msgs) == 0 {
		return p
	}
	first := msgs[0]
	p.ID = first.ID
	p.Date = time.Unix(int64(first.Date), 0).UTC()
	p.Source = source
	p.Views = first.Views
	p.Forwards = first.Forwards
	p.Reactions = Reactions(first)
	if first.GroupedID != 0 {
		for _, m := range msgs {
			p.AlbumIDs = append(p.AlbumIDs, m.ID)
		}
	}
	if ed, ok := first.GetEditDate(); ok {
		t := time.Unix(int64(ed), 0).UTC()
		p.EditedAt = &t
	}
	seenMedia := map[int64]bool{}
	var bodyParts []string
	for _, m := range msgs {
		var part string
		switch {
		case !m.RichMessage.Zero():
			part = Rich(m.RichMessage, ref)
			if len(m.Message) > 0 { // подпись/текст рядом с rich
				part = strings.TrimSpace(part + "\n\n" + Entities(m.Message, m.Entities))
			}
		default:
			part = Entities(m.Message, m.Entities)
		}
		if files := media[int64(m.ID)]; len(files) > 0 {
			for _, mf := range files {
				if seenMedia[mf.FileID] {
					continue
				}
				seenMedia[mf.FileID] = true
				p.Media = append(p.Media, model.Media{FileID: mf.FileID, Type: mf.Kind, File: strings.TrimPrefix(mf.Rel, "../"), MIME: mf.MIME, Size: mf.Size})
				// Classic-медиа и rich-вложения без ссылки в блоках: ссылку
				// добавляем в тело, если её ещё нет.
				if !strings.Contains(part, mf.Rel) {
					if part != "" {
						part += "\n\n"
					}
					part += "![" + mf.Kind + "](" + mf.Rel + ")"
				}
			}
		}
		if strings.TrimSpace(part) != "" {
			bodyParts = append(bodyParts, strings.TrimSpace(part))
		}
	}
	p.Body = strings.Join(bodyParts, "\n\n")
	return p
}
