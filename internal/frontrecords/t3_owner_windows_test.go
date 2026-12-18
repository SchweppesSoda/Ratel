package frontrecords

import (
	"os"
	"path/filepath"
	"testing"
)

func TestT3IdleOwnerCannotHideData(t *testing.T) {
	dir := t.TempDir()
	owner := filepath.Join(dir, t3Owner)
	if err := os.WriteFile(owner, nil, 0600); err != nil {
		t.Fatal(err)
	}
	journal := owner + "-journal"
	sector := make([]byte, 512)
	sector[22], sector[26] = 2, 16
	for _, offset := range []int{-1, 0, 11, 18, 22, 27, 28, 511} {
		raw := append([]byte(nil), sector...)
		if offset >= 0 {
			raw[offset]++
		}
		if err := os.WriteFile(journal, raw, 0600); err != nil {
			t.Fatal(err)
		}
		objects := doc{owner: doc{"bytes": "0"}, journal: doc{"sha256": sha(raw)}}
		if err := t3OwnerIdle(dir, objects); (err == nil) != (offset < 0) {
			t.Errorf("unexpected owner qualification at offset %d: %v", offset, err)
		}
	}
}
