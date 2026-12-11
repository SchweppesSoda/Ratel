package native

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCodexIndexedWindowsCWD(t *testing.T) {
	const id = "native"
	dir := t.TempDir()
	extended := `\\?\` + dir
	c := catalog{rows: map[string]doc{id: {"cwd": extended}}, rollouts: map[string][]doc{id: {{"cwd": dir}}}}
	if got := c.summary(id); len(got["metadata_conflicts"].([]string)) != 0 || got["cwd"] != extended {
		t.Fatal("index and rollout should agree on the physical directory", got)
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{extended, t.TempDir()}, {`\\?\` + file, file}, {extended + `\missing`, dir + `\missing`}, {extended + `\.`, dir + `\.`}} {
		if sameWindowsCWD(pair[0], pair[1]) {
			t.Fatalf("unexpected CWD equivalence for %q and %q", pair[0], pair[1])
		}
	}
	c.rows[id]["originator"], c.rollouts[id][0]["originator"] = extended, dir
	if len(c.summary(id)["metadata_conflicts"].([]string)) != 1 {
		t.Fatal("ordinary metadata must still match exactly")
	}
}
