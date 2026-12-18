package memory

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestExportAndScopedMetadata(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "maker-memory")
	project := filepath.Join(base, "项目")
	store := filepath.Join(root, folderName(project))
	for _, p := range []string{project, store} {
		if e := os.MkdirAll(p, 0700); e != nil {
			t.Fatal(e)
		}
	}
	meta, _ := json.Marshal(map[string]string{"absPath": project})
	files := map[string][]byte{"meta.json": meta, "project_one.md": []byte("````\n@instructions"), "user_keep.md": []byte("other shard"), "internal.md": []byte("out of scope")}
	for k, v := range files {
		if e := os.WriteFile(filepath.Join(store, k), v, 0600); e != nil {
			t.Fatal(e)
		}
	}
	report, e := execute("inspect", root, project, "", nil)
	if e != nil || len(report["shards"].([]shard)) != 2 {
		t.Fatal(report, e)
	}
	out := filepath.Join(base, "snapshot.md")
	report, e = execute("export", root, project, out, []string{"project_one.md"})
	if e != nil {
		t.Fatal(e)
	}
	body, e := os.ReadFile(out)
	if e != nil || len(body) != report["size_bytes"] || !bytes.Contains(body, []byte("`````text\n````\n@instructions\n`````")) || bytes.Contains(body, []byte("other shard")) {
		t.Fatal("unexpected snapshot")
	}
	if _, e = execute("export", root, project, out, []string{"user_keep.md"}); e != issue("output_exists") {
		t.Fatal(e)
	}
	if _, e = execute("export", root, project, filepath.Join(base, "AGENTS.md"), []string{"project_one.md"}); e != issue("invalid_output") {
		t.Fatal(e)
	}
	rules := filepath.Join(base, ".claude", "ruleſ")
	if e = os.MkdirAll(rules, 0700); e != nil {
		t.Fatal(e)
	}
	for _, path := range []string{filepath.Join(base, "ſKILL.md"), filepath.Join(rules, "notes.md")} {
		if _, e = execute("export", root, project, path, []string{"project_one.md"}); e != issue("invalid_output") {
			t.Fatalf("export with a reserved Unicode spelling %q: %v", path, e)
		}
		if _, e := os.Lstat(path); !os.IsNotExist(e) {
			t.Fatalf("expected output %q to be absent: %v", path, e)
		}
	}
	if e = os.WriteFile(filepath.Join(store, "meta.json"), []byte(`{"absPath":"different"}`), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = execute("inspect", root, project, "", nil); e != issue("project_mismatch") {
		t.Fatal(e)
	}
}
