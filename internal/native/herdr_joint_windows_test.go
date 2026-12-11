package native

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/herdr"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

const hbA = "11111111-1111-4111-8111-111111111111"
const hbB = "22222222-2222-4222-8222-222222222222"

func hbSample(t *testing.T) (options, string, []byte) {
	t.Helper()
	base := t.TempDir()
	root, native := filepath.Join(base, "herdr"), filepath.Join(base, "native")
	write := func(path string, body []byte) {
		if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(path, body, 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.Mkdir(native, 0700); e != nil {
		t.Fatal(e)
	}
	bin := filepath.Join(base, "synthetic-herdr.exe")
	write(bin, []byte("only a lease target"))
	pane := func(id string) doc {
		return doc{"cwd": base, "private": "secret-" + id, "agent_session": doc{"source": "herdr:codex", "agent": "codex", "kind": "id", "value": id}}
	}
	tab := doc{"panes": doc{"0": pane(hbA), "1": pane(hbB)}, "layout": doc{"Split": doc{"direction": "Horizontal", "ratio": 0.5, "first": doc{"Pane": 0}, "second": doc{"Pane": 1}}}, "zoomed": false}
	gone := doc{"panes": doc{"2": pane(hbA)}, "layout": doc{"Pane": 2}, "zoomed": false}
	value := doc{"version": 3, "active": 0, "selected": 0, "workspaces": []doc{{"identity_cwd": base, "tabs": []doc{gone, tab}, "public_tab_numbers": []int{4, 8, 99}}}}
	raw := []byte(canonical(value))
	fp, e := herdr.Fingerprint(raw)
	if e != nil {
		t.Fatal(e)
	}
	hist := doc{"version": 3, "layout_fingerprint": fp, "workspaces": []doc{{"tabs": []doc{{"panes": doc{}}, {"panes": doc{"0": doc{"ansi": hbA, "lines": 1}, "1": doc{"ansi": hbB, "lines": 1}}}}}}}
	write(filepath.Join(root, "session.json"), raw)
	write(filepath.Join(root, "session-history.json"), []byte(canonical(hist)))
	write(filepath.Join(root, "session-backups", fmt.Sprintf("session-%039d-1-0.pending", 1)), raw)
	write(filepath.Join(root, "session-snapshots", fmt.Sprintf("session-%039d-1-0.json", 2)), raw)
	write(filepath.Join(root, "sessions", "work", "session.json"), raw)
	stores := []doc{}
	for _, s := range []string{"default", "work"} {
		stores = append(stores, doc{"session": s, "engine": "codex", "root": native})
	}
	manifest := filepath.Join(base, "manifest.json")
	write(manifest, []byte(canonical(doc{"schema_version": "larj.herdr-bindings.v1", "profile_root": root, "runtime_binaries": []string{bin}, "native_stores": stores})))
	return options{"client": {"herdr"}, "herdr_bindings": {manifest}, "engine": {"codex"}, "record_id": {hbA}, "codex_bin": {filepath.Join(base, "codex.exe")}}, root, raw
}

func TestHerdrJointLease(t *testing.T) {
	opts, root, raw := hbSample(t)
	approval, e := HerdrJointPlan(opts)
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(canonical(approval), "secret-") {
		t.Fatal("pane data escaped into an approval")
	}
	v, e := hostfs.DecodeJSON([]byte(canonical(approval)))
	if e != nil {
		t.Fatal(e)
	}
	f := hbObj(v)
	tx, e := hostfs.StartFileTransaction()
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Close()
	started, called := false, false
	result, e := hbTransaction(f, tx, func(_ string, stage string, _ bool) error {
		switch stage {
		case "mutation_started":
			started = true
		case "mutation_observed":
			if !called {
				t.Fatal("front committed before native")
			}
			return tx.Commit()
		}
		return nil
	}, func() error {
		if called || !started {
			t.Fatal("invalid callback order")
		}
		called = true
		for _, name := range []string{"session.json", "session.json.tmp", "sessions/work/session.json", "session-backups/session-000000000000000000000000000000000000003-1-0.json"} {
			if os.WriteFile(filepath.Join(root, name), raw, 0600) == nil {
				t.Fatalf("write admitted under lease: %s", name)
			}
		}
		if os.Mkdir(filepath.Join(root, "sessions", "new"), 0700) == nil {
			t.Fatal("session appeared during native dispatch")
		}
		return nil
	})
	if e != nil || result.Goal != "complete" || !called {
		t.Fatalf("lease or commit failed: %v, called=%v", e, called)
	}
	for _, name := range []string{"session.json", "session-history.json", "sessions/work/session.json"} {
		b, e := os.ReadFile(filepath.Join(root, name))
		if e != nil || bytes.Contains(b, []byte(hbA)) || !bytes.Contains(b, []byte(hbB)) {
			t.Fatal(name, e)
		}
		if name == "session.json" && (!bytes.Contains(b, []byte(`"next_public_tab_number":100`)) || !bytes.Contains(b, []byte(`"public_tab_numbers":[8]`))) {
			t.Fatal("survivor renumbered")
		}
	}
	if _, _, e = AuditHerdrHistory(root); e != nil {
		t.Fatal(e)
	}
}

func TestHerdrJointRejectsUnselectedPaneAndReplacedBackup(t *testing.T) {
	opts, root, _ := hbSample(t)
	f, e := HerdrJointPlan(opts)
	if e != nil {
		t.Fatal(e)
	}
	opts["record_id"] = []string{"default/workspaces/0/tabs/0/panes/2"}
	if _, e = HerdrJointPlan(opts); e == nil {
		t.Fatal("extra current pane accepted")
	}
	path := filepath.Join(root, "session-backups", fmt.Sprintf("session-%039d-1-0.pending", 1))
	data, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(path, filepath.Join(root, "saved")); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, data, 0600); e != nil {
		t.Fatal(e)
	}
	v, e := hostfs.DecodeJSON([]byte(canonical(f)))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = hbCheckBefore(hbObj(v)); e == nil {
		t.Fatal("same bytes on a different file admitted")
	}
}
