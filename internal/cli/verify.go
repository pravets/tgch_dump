package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"

	"github.com/pravets/tgch_dump/internal/store"
)

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// Verify checks archive consistency for a channel and returns human-readable problems.
func Verify(s *store.Store, slug string) []string {
	var problems []string
	st, err := s.LoadState(slug)
	if err != nil {
		return []string{fmt.Sprintf("state: %v", err)}
	}
	ids, err := s.IDs(slug)
	if err != nil {
		return []string{fmt.Sprintf("list posts: %v", err)}
	}
	for _, id := range ids {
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
