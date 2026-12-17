package fetch

import (
	"sort"

	"github.com/gotd/td/tg"
)

// groupedID returns the album id of a message. GetGroupedID consults the TL
// flags word, which may be unset on messages constructed in tests; fall back to
// the field value itself so both real and synthetic messages work.
func groupedID(m *tg.Message) int64 {
	if m == nil {
		return 0
	}
	if gid, ok := m.GetGroupedID(); ok {
		return gid
	}
	return m.GroupedID
}

// Group splits messages (given newest-first) into posts.
// Consecutive messages sharing GroupedID form one album, ordered by ID ascending.
// Each group gets ID of its first (lowest-ID) message.
func Group(msgs []*tg.Message) [][]*tg.Message {
	var out [][]*tg.Message
	var album []*tg.Message
	var albumKey int64
	flush := func() {
		if len(album) == 0 {
			return
		}
		sort.Slice(album, func(i, j int) bool { return album[i].ID < album[j].ID })
		out = append(out, album)
		album = nil
		albumKey = 0
	}
	for _, m := range msgs {
		if m == nil {
			continue
		}
		gid := groupedID(m)
		if gid != 0 {
			if albumKey != 0 && gid != albumKey {
				flush()
			}
			albumKey = gid
			album = append(album, m)
			continue
		}
		flush()
		out = append(out, []*tg.Message{m})
	}
	flush()
	return out
}
