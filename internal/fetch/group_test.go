package fetch

import (
	"testing"

	"github.com/gotd/td/tg"
)

func TestGroupAlbum(t *testing.T) {
	in := []*tg.Message{
		{ID: 12, GroupedID: 9},
		{ID: 11, GroupedID: 9},
		{ID: 10, GroupedID: 9},
		{ID: 9},
		{ID: 8},
	}
	got := Group(in)
	if len(got) != 3 {
		t.Fatalf("groups = %d", len(got))
	}
	// альбом: один пост, id = 10 (первый по возрастанию), внутри [10,11,12]
	if len(got[0]) != 3 || got[0][0].ID != 10 || got[0][2].ID != 12 {
		t.Fatalf("album = %v", ids(got[0]))
	}
	// одиночные идут от новых к старым
	if got[1][0].ID != 9 || got[2][0].ID != 8 {
		t.Fatalf("singles = %v %v", ids(got[1]), ids(got[2]))
	}
}

func ids(m []*tg.Message) []int {
	out := make([]int, len(m))
	for i, x := range m {
		out[i] = x.ID
	}
	return out
}
