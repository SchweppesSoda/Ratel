package records

import (
	"os"
	"path/filepath"
	"testing"
)

func TestClaudeJointManifest(t *testing.T) {
	root := t.TempDir()
	const a = "aaaaaaaa-1111-4111-8111-111111111111"
	const b = "bbbbbbbb-2222-4222-8222-222222222222"
	write := func(rel, body string) string {
		path := filepath.Join(root, rel)
		if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(path, []byte(body), 0600); e != nil {
			t.Fatal(e)
		}
		return path
	}
	row := "{\"sessionId\":\"" + a + "\",\"parentUuid\":\"" + b + "\"}\n"
	write("projects/one/"+a+".jsonl", row)
	write("projects/two/"+a+".jsonl", row)
	write("projects/one/"+a+"/subagents/agent-test.jsonl", row)
	write("projects/one/"+b+".jsonl", "{\"sessionId\":\""+b+"\"}\n")
	write("debug/"+a+".txt", "debug")
	write("debug/"+a+".txt.bak", "shared")
	write("todos/"+a+"-agent-a.json", "{}")
	write("todos/"+a+"-agent-!.json", "shared")
	keep := write("tasks/"+b+"/file", "keeper")
	before, e := claudeSnapshot(root, a, false)
	if e != nil {
		t.Fatal(e)
	}
	payload := asObject(asObject(asObject(before["selected"])["impact"])["external_action_payload"])
	manifest := objectValues(payload["manifest"])
	if len(manifest) != 7 || len(stringValues(payload["transcript_paths"])) != 2 || len(objectValues(before["retained"])) != 1 {
		t.Fatal("unexpected Claude manifest", manifest)
	}
	if e = os.Rename(keep, keep+".original"); e != nil {
		t.Fatal(e)
	}
	write("tasks/"+b+"/file", "keeper")
	now, e := claudeSnapshot(root, a, false)
	if e != nil || hashJSON(now["retained"]) == hashJSON(before["retained"]) {
		t.Fatal("lost retained file replacement", e)
	}
	write("projects/three/"+a+"/subagents/agent-z.jsonl", row)
	if _, e = claudeSnapshot(root, a, false); e == nil {
		t.Fatal("accepted an orphaned project sidecar")
	}
}
