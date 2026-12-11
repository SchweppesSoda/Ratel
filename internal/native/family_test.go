package native

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestFamilyRequiresPhysicalAndMetadataAgreement(t *testing.T) {
	c := newCatalog(t.TempDir())
	root, child, neighbor := "09179224-0ab8-4f0c-bef3-45cc8a6fccbb", "fca14187-0f84-4483-98b6-892cbafc8478", "48fece39-830a-4eab-b038-08ee6926c050"
	path := func(id string) string {
		return filepath.Join(c.root, "sessions", "2026", "10", "23", "rollout-2026-10-23T05-30-00-"+id+".jsonl")
	}
	for _, id := range []string{root, child, neighbor} {
		var source any = "cli"
		if id == child {
			source = doc{"subagent": doc{"thread_spawn": doc{"parent_thread_id": root}}}
		}
		put(t, path(id), doc{"type": "session_meta", "payload": doc{"id": id, "source": source}})
		c.rows[id] = doc{"id": id, "rollout_path": path(id), "source": source}
		c.rollouts[id] = []doc{{"thread_id": id, "source": source, "path": path(id)}}
	}
	c.edgeStatus = map[[2]string]string{{root, child}: "completed"}
	c.lineage()
	if e := c.qualifiedFamily(root); e != nil {
		t.Fatal(e)
	}
	c.edgeStatus[[2]string{root, child}] = "running"
	if c.qualifiedFamily(root) == nil {
		t.Fatal("accepted a live or missing physical edge")
	}
	c.edgeStatus[[2]string{root, child}] = "completed"
	c.rows[child]["source"] = "cli"
	if c.qualifiedFamily(root) == nil {
		t.Fatal("accepted rollout evidence without an independent index source")
	}
	c.rows[child]["source"] = c.rollouts[child][0]["source"]
	c.rows[neighbor]["rollout_path"] = path(child)
	c.claims = nil
	if c.qualifiedFamily(root) == nil {
		t.Fatal("accepted a selected rollout claimed by a neighboring index row")
	}
}

func TestFrozenCascadeRejectsOverlappingTargets(t *testing.T) {
	root := t.TempDir()
	d := doc{"root": root, "protection_paths": []any{root}, "selected": doc{"first": "action-one", "second": "action-two"}, "cascade_descendants": doc{"first": []any{"child"}, "second": []any{"child"}}}
	if _, err := frozenProof(d); err == nil {
		t.Fatal("overlapping descendant accepted")
	}
	d["cascade_descendants"] = doc{"first": []any{"child"}}
	d["selected_leaf_digests"] = doc{"first": strings.Repeat("a", 64), "second": strings.Repeat("b", 64), "child": strings.Repeat("c", 64)}
	z, err := frozenProof(d)
	if err != nil || len(z.affected("first")) != 2 || len(z.affected("second")) != 1 {
		t.Fatal(err, z)
	}
}
