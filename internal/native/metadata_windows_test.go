package native

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMissingProjectSpellingRequiresOneUnambiguousMissingLeaf(t *testing.T) {
	c := newCatalog(t.TempDir())
	path := filepath.Join(t.TempDir(), "old-project")
	c.rows[desktopA] = doc{"cwd": `\\?\` + path}
	c.rollouts[desktopA] = []doc{{"cwd": path}}
	conflicts := c.summary(desktopA)["metadata_conflicts"].([]string)
	if !c.missingProjectSpelling(desktopA, conflicts) {
		t.Fatal(conflicts)
	}
	if c.missingProjectSpelling(desktopA, append(conflicts, "originator differs")) {
		t.Fatal("extra conflict accepted")
	}
	for _, p := range []string{path + "2", filepath.Join(path, "nested")} {
		c.rollouts[desktopA][0]["cwd"] = p
		if c.missingProjectSpelling(desktopA, conflicts) {
			t.Fatal(p)
		}
	}
	c.rollouts[desktopA][0]["cwd"] = path
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if c.missingProjectSpelling(desktopA, conflicts) {
		t.Fatal("existing file accepted")
	}
}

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
