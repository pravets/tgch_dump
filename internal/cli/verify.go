package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/pravets/tgch_dump/internal/store"
)

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// Verify checks archive consistency for a channel and returns human-readable problems.
func Verify(s *store.Store, slug string) []string {
	var problems []string
	if _, err := os.Stat(filepath.Join(s.ChannelDir(slug), "state.json")); err != nil {
		return []string{fmt.Sprintf("channel dir/state.json missing: %s", slug)}
	}
	st, err := s.LoadState(slug)
	if err != nil {
		return []string{fmt.Sprintf("state: %v", err)}
	}
	ids, err := s.IDs(slug)
	if err != nil {
		return []string{fmt.Sprintf("list posts: %v", err)}
	}
	for key := range st.Hashes {
		id, err := strconv.Atoi(key)
		if err != nil || !s.Exists(slug, id) {
			problems = append(problems, fmt.Sprintf("post %s listed in state but missing on disk", key))
		}
	}
	for _, id := range ids {
		if _, ok := st.Hashes[fmt.Sprint(id)]; !ok {
			problems = append(problems, fmt.Sprintf("post %d not indexed in state", id))
		}
		p, raw, err := s.ReadPost(slug, id)
		if err != nil {
			problems = append(problems, fmt.Sprintf("post %d: %v", id, err))
			continue
		}
		if p.ID != id {
			problems = append(problems, fmt.Sprintf("post %d: frontmatter id=%d", id, p.ID))
		}
		if want, ok := st.Hashes[fmt.Sprint(id)]; ok && want != sha256Hex(raw) {
			problems = append(problems, fmt.Sprintf("post %d: hash mismatch (allows deleted/edited)", id))
		}
		for _, m := range p.Media {
			if _, err := os.Stat(filepath.Join(s.ChannelDir(slug), m.File)); err != nil {
				problems = append(problems, fmt.Sprintf("post %d: media missing: %s", id, m.File))
			}
		}
	}
	return problems
}
