package native

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNativeTitledFamilyFreezesIndexAndRecovery(t *testing.T) {
	c := newCatalog(t.TempDir())
	const root = "74cc5d50-93b2-4c7e-8f4a-0cf170812655"
	const child = "204778ce-6c6a-42cb-a6f1-4bab32cae1dd"
	const neighbor = "77290ec9-5e82-468d-9c96-91674a7c3208"
	c.children[root] = map[string]bool{child: true}
	path := filepath.Join(c.root, aggregateName)
	line := func(id, title string) string { return canonical(doc{"id": id, "thread_name": title}) + "\n" }
	keep := line(neighbor, "retained")
	write := func(raw string) {
		t.Helper()
		if e := os.WriteFile(path, []byte(raw), 0600); e != nil {
			t.Fatal(e)
		}
	}
	before := line(child, "first") + keep + line(child, "second")
	write(before)
	c.readLegacy()
	proof, e := freezeTitleIndex(c, []string{root})
	if e != nil {
		t.Fatal(e)
	}
	z := writeProof{root: c.root, titleIndex: proof}
	if e = z.checkTitleIndex(false); e != nil || proof["lines"] != 2 {
		t.Fatal(e, proof)
	}
	write(before + keep)
	if z.checkTitleIndex(false) == nil {
		t.Fatal("accepted drift before dispatch")
	}
	write(keep + keep)
	if z.checkTitleIndex(true) == nil {
		t.Fatal("accepted a changed neighbor")
	}
	write(keep)
	if e = z.checkTitleIndex(true); e != nil {
		t.Fatal(e)
	}
}

func TestTitleEvidenceRejectsSameCountDrift(t *testing.T) {
	root := t.TempDir()
	const id = "204778ce-6c6a-42cb-a6f1-4bab32cae1dd"
	put(t, filepath.Join(root, "state_5.sqlite"), doc{})
	path := filepath.Join(root, aggregateName)
	write := func(name string) {
		t.Helper()
		data := canonical(doc{"id": id, "thread_name": name}) + "\n"
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, mode := range []string{"content", "replacement"} {
		t.Run(mode, func(t *testing.T) {
			write("alpha")
			c := newCatalog(root)
			c.readLegacy()
			targets := []doc{{"native_thread_id": id}}
			if c.selectionEvidence(targets)["title_index_verified"] != true {
				t.Fatal("valid inventory refused")
			}
			if mode == "content" {
				write("bravo")
			} else {
				if err := os.Rename(path, path+".old"); err != nil {
					t.Fatal(err)
				}
				write("alpha")
			}
			if c.selectionEvidence(targets)["title_index_verified"] != false {
				t.Error("reported a different generation as reviewed")
			}
			if _, err := freezeTitleIndex(c, []string{id}); err == nil {
				t.Error("mixed old inventory and new writer image")
			}
		})
	}
}

func TestSelectIndexOnlyGuardian(t *testing.T) {
	c := newCatalog(t.TempDir())
	const id = "204778ce-6c6a-42cb-a6f1-4bab32cae1dd"
	const neighbor = "77290ec9-5e82-468d-9c96-91674a7c3208"
	path := filepath.Join(c.root, "sessions", "rollout-2026-12-09T08-45-00-"+id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	c.rows[id] = doc{"id": id, "source": `{"subagent":{"other":"guardian"}}`, "rollout_path": path}
	put(t, filepath.Join(c.root, "state_5.sqlite"), doc{})
	if err := os.WriteFile(filepath.Join(c.root, aggregateName), []byte(canonical(doc{"id": id})+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c.readLegacy()
	report := c.selectionEvidence([]doc{{"native_thread_id": id}})
	item := report["records"].(doc)[id].(doc)
	if report["title_index_verified"] != true || report["lf_lines"] != 1 || item["title_lines"] != 1 || item["missing_guardian"] != true || report["authorizes_delete"] != false {
		t.Fatal(report)
	}
	if root, e := c.selectedFamily([]string{id}); e != nil || root != id {
		t.Fatal(root, e)
	}
	c.rows[neighbor] = doc{"id": neighbor, "rollout_path": path}
	c.claims = nil
	if _, e := c.selectedFamily([]string{id}); e == nil {
		t.Fatal("accepted a shared missing locator")
	}
	delete(c.rows, neighbor)
	c.claims = nil
	c.parents[id] = map[string]bool{neighbor: true}
	if _, e := c.selectedFamily([]string{id}); e == nil {
		t.Fatal("accepted a Guardian with unresolved lineage")
	}
	delete(c.parents, id)
	c.rows[id]["source"] = "cli"
	if _, e := c.selectedFamily([]string{id}); e == nil {
		t.Fatal("accepted a general missing rollout")
	}
}

// Set RATEL_TEST_CODEX_BIN to exercise the installed provider against synthetic records.
func TestProviderDeletesTitledGuardianAndConversation(t *testing.T) {
	root, binary, db := providerStore(t)
	ids := []string{"74cc5d50-93b2-4c7e-8f4a-0cf170812655", "204778ce-6c6a-42cb-a6f1-4bab32cae1dd", "77290ec9-5e82-468d-9c96-91674a7c3208"}
	index := providerThread(t, db, root, ids[0], "", "cli")
	index += providerThread(t, db, root, ids[1], "", "index-only")
	index += providerThread(t, db, root, ids[2], "", "cli")
	if e := os.WriteFile(filepath.Join(root, aggregateName), []byte(index), 0600); e != nil {
		t.Fatal(e)
	}
	for _, id := range ids[:2] {
		o := options{"codex_home": {root}, "codex_bin": {binary}, "thread_id": {id}}
		_, p, e := buildTopDelete(root, binary, []string{id}, "fixture-"+id, filepath.Join(root, "unused"), nil)
		if e != nil {
			t.Fatal(e)
		}
		d, e := frozenDocument(p)
		if e != nil {
			t.Fatal(e)
		}
		result, e := executeNativeBatch(o, p, 30*time.Second, d, nil)
		if e != nil || result["goal_status"] != "complete" {
			t.Fatalf("provider deletion: %v %v", e, result)
		}
		fact, e := p.proof.verifyEnd(true, p.proof.keepers())
		if e != nil || fact.Goal != "complete" {
			t.Fatal(fact, e)
		}
	}
}
