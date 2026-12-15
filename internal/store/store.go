package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/pravets/tgch_dump/internal/model"
)

const SchemaVersion = 1

type State struct {
	SchemaVersion int               `json:"schema_version"`
	ChannelID     int64             `json:"channel_id"`
	AccessHash    int64             `json:"access_hash"`
	Username      string            `json:"username,omitempty"`
	Title         string            `json:"title,omitempty"`
	LastMessageID int               `json:"last_message_id"`
	Messages      int               `json:"messages,omitempty"`
	Hashes        map[string]string `json:"hashes,omitempty"`
	LastScanUnix  int64             `json:"last_scan_unix,omitempty"`
}

type Store struct{ root string }

func Open(root string) (*Store, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	return &Store{root: root}, nil
}

func (s *Store) ChannelDir(slug string) string { return filepath.Join(s.root, slug) }

func (s *Store) postsDir(slug string) string { return filepath.Join(s.ChannelDir(slug), "posts") }

func (s *Store) mediaDir(slug string, id int) string {
	return filepath.Join(s.ChannelDir(slug), "media", strconv.Itoa(id))
}

func (s *Store) WritePost(slug string, p model.Post, raw []byte) error {
	if err := os.MkdirAll(s.postsDir(slug), 0o755); err != nil {
		return err
	}
	md := renderMD(p)
	if err := AtomicWrite(filepath.Join(s.postsDir(slug), fmt.Sprintf("%d.md", p.ID)), []byte(md), 0o644); err != nil {
		return err
	}
	return AtomicWrite(filepath.Join(s.postsDir(slug), fmt.Sprintf("%d.json", p.ID)), raw, 0o644)
}

func renderMD(p model.Post) string {
	fm, _ := yaml.Marshal(p) // Body has yaml:"-"
	return "---\n" + string(fm) + "---\n\n" + p.Body + "\n"
}

func (s *Store) ReadPost(slug string, id int) (model.Post, []byte, error) {
	var p model.Post
	md, err := os.ReadFile(filepath.Join(s.postsDir(slug), fmt.Sprintf("%d.md", id)))
	if err != nil {
		return p, nil, err
	}
	raw, err := os.ReadFile(filepath.Join(s.postsDir(slug), fmt.Sprintf("%d.json", id)))
	if err != nil {
		return p, nil, err
	}
	fm, body, err := splitFrontmatter(string(md))
	if err != nil {
		return p, nil, err
	}
	if err := yaml.Unmarshal([]byte(fm), &p); err != nil {
		return p, nil, err
	}
	p.Body = strings.TrimSuffix(body, "\n")
	return p, raw, nil
}

func splitFrontmatter(md string) (fm, body string, err error) {
	const sep = "---\n"
	if !strings.HasPrefix(md, sep) {
		return "", "", errors.New("missing frontmatter")
	}
	rest := md[len(sep):]
	i := strings.Index(rest, "\n---\n")
	if i < 0 {
		return "", "", errors.New("unterminated frontmatter")
	}
	return rest[:i+1], strings.TrimPrefix(rest[i+5:], "\n"), nil
}

func (s *Store) MarkDeleted(slug string, id int) error {
	p, raw, err := s.ReadPost(slug, id)
	if err != nil {
		return err
	}
	if p.Deleted && strings.Contains(p.Body, "#deleted") {
		return nil
	}
	p.Deleted = true
	if !strings.Contains(p.Body, "\n#deleted") && p.Body != "#deleted" {
		p.Body = strings.TrimRight(p.Body, "\n") + "\n\n#deleted"
	}
	return s.WritePost(slug, p, raw)
}

func (s *Store) Exists(slug string, id int) bool {
	_, err := os.Stat(filepath.Join(s.postsDir(slug), fmt.Sprintf("%d.md", id)))
	return err == nil
}

// RemovePost removes a post's markdown and raw JSON files. Media files under
// the channel's media directory are retained.
func (s *Store) RemovePost(slug string, id int) error {
	for _, ext := range []string{".md", ".json"} {
		p := filepath.Join(s.postsDir(slug), fmt.Sprintf("%d%s", id, ext))
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func (s *Store) IDs(slug string) ([]int, error) {
	ents, err := os.ReadDir(s.postsDir(slug))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []int
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		id, err := strconv.Atoi(strings.TrimSuffix(e.Name(), ".md"))
		if err == nil {
			ids = append(ids, id)
		}
	}
	sort.Ints(ids)
	return ids, nil
}

func (s *Store) LoadState(slug string) (State, error) {
	var st State
	data, err := os.ReadFile(filepath.Join(s.ChannelDir(slug), "state.json"))
	if os.IsNotExist(err) {
		return State{SchemaVersion: SchemaVersion}, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return st, err
	}
	if st.Hashes == nil {
		st.Hashes = map[string]string{}
	}
	return st, nil
}

func (s *Store) SaveState(slug string, st State) error {
	if st.SchemaVersion == 0 {
		st.SchemaVersion = SchemaVersion
	}
	if err := os.MkdirAll(s.ChannelDir(slug), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return AtomicWrite(filepath.Join(s.ChannelDir(slug), "state.json"), data, 0o644)
}

func AtomicWrite(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(perm); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
