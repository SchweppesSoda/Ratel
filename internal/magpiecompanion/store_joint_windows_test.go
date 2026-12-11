package magpiecompanion

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

func TestMagpieJointPrivateStores(t *testing.T) {
	root := t.TempDir()
	cfg, cache, native := filepath.Join(root, "config"), filepath.Join(root, "config", "cache"), filepath.Join(root, "provider")
	const selected = "d5d3e020-4ae5-4715-bc2c-0e6c46499309"
	id := Key{Agent: "codex", ID: selected}
	key := keyDigest(id)
	bucket := filepath.Join(cfg, "gateway-conversations", "2026-12-09", key)
	for _, dir := range []string{filepath.Join(cache, "codex-windows"), bucket, native} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(native, selected+".jsonl")
	keep := []byte("{ \"agent\":\"codex\", \"session\":\"other\" }\r\n")
	row := []byte("{\"agent\":\"codex\",\"session\":\"" + selected + "\"}\n")
	usage := filepath.Join(cfg, "usage.jsonl")
	derived := filepath.Join(cache, "log-v1.bin")
	shard := filepath.Join(cache, "codex-windows", sum([]byte(path))+".gob")
	for name, data := range map[string][]byte{usage: append(row, keep...), filepath.Join(bucket, "turns.jsonl"): row, derived: []byte("derived"), shard: []byte("\x00MW1test"), path: []byte("synthetic")} {
		if err := os.WriteFile(name, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	scan := func() []*Store {
		stores, _, e := Inspect(cfg, cache, []Record{{Engine: "codex", Root: native, ID: selected, GatewayKeys: []Key{id}}}, []string{path})
		if e != nil {
			t.Fatal(e)
		}
		return stores
	}
	start := scan()
	for i, want := range start {
		if want.After == want.Before {
			t.Fatal("empty batch")
		}
		for _, commit := range []bool{false, true} {
			st := scan()[i]
			if st.Before != want.Before || st.After != want.After {
				t.Fatal("rollback or sibling changed the scope")
			}
			tx, e := hostfs.StartFileTransaction()
			if e != nil {
				t.Fatal(e)
			}
			defer tx.Close()
			called := 0
			if e = st.Stage(tx, func() error { called++; return nil }); e != nil || called != 1 {
				t.Fatal(i, called, e)
			}
			if commit {
				if e = tx.Commit(); e != nil {
					t.Fatal(e)
				}
			}
			tx.Close()
		}
		now := scan()[i]
		if now.Before != want.After || now.Before != now.After {
			t.Fatal("postcondition mismatch", i, now.Proof(), want.Proof())
		}
	}
	got, err := os.ReadFile(usage)
	if err != nil || !bytes.Equal(got, keep) {
		t.Fatal("retained row changed", err)
	}
	for _, name := range []string{bucket, derived, shard} {
		if _, err = os.Lstat(name); !os.IsNotExist(err) {
			t.Fatal("selected object remains", name, err)
		}
	}
}
