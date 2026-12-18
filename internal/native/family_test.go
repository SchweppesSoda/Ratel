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
	if _, e := c.familyRequests(root, false); e != nil {
		t.Fatal(e)
	}
	c.edgeStatus[[2]string{root, child}] = "open"
	if _, e := c.familyRequests(root, false); e == nil {
		t.Fatal("manual caller admitted an open edge")
	}
	if ids, e := c.familyRequests(root, true); e != nil || canonical(ids) != canonical([]string{root}) {
		t.Fatal(ids, e)
	}
	delete(c.edgeStatus, [2]string{root, child})
	if _, e := c.familyRequests(root, true); e == nil {
		t.Fatal("unlinked ordinary child accepted")
	}
	guardian := `{"subagent":{"other":"guardian"}}`
	c.rows[child]["source"] = guardian
	c.rollouts[child][0]["parent_thread_id"] = root
	if _, e := c.familyRequests(root, true); e == nil {
		t.Fatal("mixed sources accepted")
	}
	spawn := c.rollouts[child][0]["source"]
	c.rollouts[child][0]["source"] = guardian
	c.guardianHeaders = map[string]bool{child: true}
	if ids, e := c.familyRequests(root, true); e != nil || canonical(ids) != canonical([]string{child, root}) {
		t.Fatal(ids, e)
	}
	if _, e := c.familyRequests(root, false); e == nil {
		t.Fatal("implicit selection admitted an extra RPC")
	}
	c.edge(child, neighbor)
	if _, e := c.familyRequests(root, true); e == nil {
		t.Fatal("Guardian with a descendant accepted")
	}
	delete(c.children, child)
	delete(c.parents, neighbor)
	delete(c.guardianHeaders, child)
	c.rows[child]["source"], c.rollouts[child][0]["source"] = spawn, spawn
	delete(c.rollouts[child][0], "parent_thread_id")
	c.edgeStatus[[2]string{root, child}] = "running"
	if _, e := c.familyRequests(root, true); e == nil {
		t.Fatal("accepted a live or missing physical edge")
	}
	c.edgeStatus[[2]string{root, child}] = "completed"
	c.rows[child]["source"] = `{"subagent":{"thread_spawn":{"parent_thread_id":"other","parent_thread_id":"` + root + `"}}}`
	if _, e := c.familyRequests(root, true); e == nil {
		t.Fatal("duplicate parent selected the last UUID")
	}
	c.rows[child]["source"] = "cli"
	if _, e := c.familyRequests(root, true); e == nil {
		t.Fatal("accepted rollout evidence without an independent index source")
	}
	c.rows[child]["source"] = c.rollouts[child][0]["source"]
	c.rows[neighbor]["rollout_path"] = path(child)
	c.claims = nil
	if _, e := c.familyRequests(root, true); e == nil {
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

func TestIntermediateReviewEvidence(t *testing.T) {
	base := newCatalog(t.TempDir())
	base.hasDB = true
	base.rows["root"] = doc{"id": "root"}
	base.rows["keeper"] = doc{"id": "keeper"}
	base.rows["review"] = doc{"id": "review"}
	base.edge("root", "review")
	leaves, err := digestLeaves(base, true)
	if err != nil {
		t.Fatal(err)
	}
	z := writeProof{leaves: leaves}
	for _, scenario := range []string{"ok", "changed keeper", "changed parent", "edge appeared", "index remains", "new child", "missing parent"} {
		now := newCatalog(base.root)
		now.hasDB = true
		now.rows["root"] = shallow(base.rows["root"])
		now.rows["keeper"] = shallow(base.rows["keeper"])
		switch scenario {
		case "changed keeper":
			now.rows["keeper"]["source"] = "other"
		case "changed parent":
			now.rows["root"]["source"] = "other"
		case "edge appeared":
			now.edge("root", "review")
		case "index remains":
			now.legacy["review"] = map[string]bool{}
		case "new child":
			now.edge("root", "new")
		case "missing parent":
			delete(now.rows, "root")
		}
		if err := z.checkReviewChange(base, now, map[string]bool{"review": true}); (err == nil) != (scenario == "ok") {
			t.Fatal(scenario, err)
		}
	}
}
