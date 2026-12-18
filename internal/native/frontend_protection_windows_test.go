package native

import (
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

func TestDesktopProtectionParent(t *testing.T) {
	root, exe, id := jointNativeSample(t)
	dir := filepath.Join(root, "sqlite")
	for _, path := range []string{dir, filepath.Join(os.Getenv("APPDATA"), "Cindy")} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	profile := filepath.Join(os.Getenv("USERPROFILE"), ".t3", "userdata")
	if err := os.MkdirAll(profile, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "server-owner.sqlite"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "state_5.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("CREATE TABLE threads(id TEXT,rollout_path TEXT)"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	o := options{"delete_action": {"plan"}, "client": {"native"}, "engine": {"codex"}, "codex_home": {root}, "codex_bin": {exe}, "record_id": {id}, "progress": {"true"}}
	adapters := map[string]JointAdapter{"native": {Plan: DesktopJointPlan, Front: DesktopJointFront}}
	result, rc, ok := JointOperation([]string{"delete"}, o, adapters)
	if !ok || rc != 0 {
		t.Fatal(rc, result)
	}
	p := result.(doc)
	if len(p["approved_directory_metadata"].([]any)) != 7 {
		t.Fatal("missing independent directory or its parent")
	}
	q := options{"operation_id": {str(p["operation_id"])}, "progress": {"true"}}
	if got, rc, _ := JointOperation([]string{"operation", "status"}, q, adapters); rc != 0 || got.(doc)["goal_status"] != "ready" {
		t.Fatal(rc, got)
	}
	if err = os.WriteFile(filepath.Join(os.Getenv("APPDATA"), "Cindy", "new.db"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if got, rc, _ := JointOperation([]string{"operation", "status"}, q, adapters); rc == 0 || got.(doc)["mutation_started"] != false {
		t.Fatal(rc, got)
	}
}

func TestDesktopVacantSources(t *testing.T) {
	root, exe, id := jointNativeSample(t)
	home := os.Getenv("USERPROFILE")
	roaming := os.Getenv("APPDATA")
	shared := filepath.Join(roaming, "Cindy")
	empty := filepath.Join(home, ".paseo")
	guarded := []string{empty, filepath.Join(home, ".t3"), filepath.Join(roaming, "CindyGlobal"),
		filepath.Join(roaming, "Paseo"), filepath.Join(roaming, "t3code-v2"), shared}
	for _, dir := range guarded {
		if dir == shared {
			dir = filepath.Join(shared, "shared-system-skills")
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	front := frontendApproval{"native", filepath.Join(root, "sqlite"), "fixture", nil}
	c := preparedSnapshot(root)
	opts := options{"codex_home": {root}, "codex_bin": {exe}, "thread_id": {id}}
	if _, err := approveManual(c, opts); err == nil {
		t.Fatal("manual dispatch inherited Desktop-only authority")
	}
	p, err := approveBoundManual(c, opts, front)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := hostfs.DecodeJSON([]byte(canonical(p.proof.wire())))
	if err != nil {
		t.Fatal(err)
	}
	z, err := frozenProof(raw.(doc))
	if err != nil || len(z.vacant) != len(guarded) {
		t.Fatal(err, z.vacant)
	}
	if err = z.validateSource(nil); err == nil {
		t.Fatal("missing joint authority accepted")
	}
	z.frontend = front
	release, _, err := guardJointTransaction(&z, nil)
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer release()
		for _, path := range guarded {
			if err := os.WriteFile(filepath.Join(path, "new.db"), nil, 0600); err == nil {
				t.Fatalf("concurrent registration admitted in %s", path)
			}
		}
		if err := z.validateSource(nil); err != nil {
			t.Fatal(err)
		}
	}()
	if err := z.validateSource(nil); err != nil {
		t.Fatal(err)
	}
	for i, path := range guarded {
		if err := os.WriteFile(filepath.Join(path, "new.db"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		var obstacles frontendObstacles
		if err = z.validateSource(nil); !errors.As(err, &obstacles) || len(obstacles) != i+1 {
			t.Fatalf("late registration in %s, expected %d protected roots, got %v", path, i+1, err)
		}
	}
	for _, path := range guarded {
		if err := os.Remove(filepath.Join(path, "new.db")); err != nil {
			t.Fatal(err)
		}
	}
	if err = z.validateSource(nil); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(empty, empty+".old"); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(empty, 0700); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(z.validateSource(nil), changed) {
		t.Fatal("replacement directory accepted")
	}
}

func TestDesktopMetadataLease(t *testing.T) {
	for _, kind := range []string{"owner", "manifest"} {
		t.Run(kind, func(t *testing.T) {
			root, exe, id := jointNativeSample(t)
			home, roaming := os.Getenv("USERPROFILE"), os.Getenv("APPDATA")
			t.Setenv("PASEO_HOME", filepath.Join(home, ".paseo"))
			t.Setenv("T3CODE_HOME", filepath.Join(home, "custom"))
			dir := filepath.Join(home, ".t3", "userdata")
			leaf := "server-owner.sqlite"
			if kind == "manifest" {
				dir = filepath.Join(roaming, "CindyGlobal")
				leaf = "cindy.db" + migrationSuffix
			}
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, leaf)
			var data []byte
			if kind == "manifest" {
				data = []byte(canonical(doc{"version": 1, "legacyBaselineVersion": 1, "migrations": []doc{{"fileName": "0001_init.sql", "seq": 1, "sqlHash": sha(nil), "scriptHash": nil}}}))
			}
			write := func(b []byte) {
				t.Helper()
				if err := os.WriteFile(path, b, 0600); err != nil {
					t.Fatal(err)
				}
			}
			write(data)
			if kind == "owner" {
				sector := make([]byte, 512)
				sector[22] = 2
				if err := os.WriteFile(path+"-journal", sector, 0600); err != nil {
					t.Fatal(err)
				}
			}
			front := frontendApproval{"native", filepath.Join(root, "sqlite"), "fixture", nil}
			opts := options{"codex_home": {root}, "codex_bin": {exe}, "thread_id": {id}}
			p, err := approveBoundManual(preparedSnapshot(root), opts, front)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := hostfs.DecodeJSON([]byte(canonical(p.proof.wire())))
			if err != nil {
				t.Fatal(err)
			}
			z, err := frozenProof(raw.(doc))
			if err != nil {
				t.Fatal(err)
			}
			z.frontend = front
			release, _, err := guardJointTransaction(&z, nil)
			if err != nil {
				t.Fatal("lease", err)
			}
			func() {
				defer release()
				for _, f := range []string{path, filepath.Join(dir, "new.db"), path + "-wal", path + "-shm", path + "-journal"} {
					if err := os.WriteFile(f, []byte("new"), 0600); err == nil {
						t.Fatal("writer admitted", f)
					}
				}
				if err := os.Link(path, filepath.Join(t.TempDir(), "late-link")); err == nil {
					t.Fatal("concurrent hard link admitted")
				}
				if err := os.Rename(dir, dir+".replaced"); err == nil {
					t.Fatal("directory replaced")
				}
				if err := z.validateSource(nil); err != nil {
					t.Fatal(err)
				}
			}()
			if err := z.validateSource(nil); err != nil {
				t.Fatal(err)
			}
			writer, err := os.OpenFile(path, os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			if close, _, err := guardJointTransaction(&z, nil); err == nil {
				close()
				t.Error("existing writer admitted")
			}
			writer.Close()
			if kind == "manifest" {
				write(append(data, ' '))
				if z.validateSource(nil) == nil {
					t.Fatal("same shape different digest accepted")
				}
				write(data)
			}
			if err := os.Link(path, filepath.Join(t.TempDir(), "alias")); err != nil {
				t.Fatal(err)
			}
			if z.validateSource(nil) == nil {
				t.Fatal("alias accepted")
			}
			if err := os.Rename(path, path+".old"); err != nil {
				t.Fatal(err)
			}
			write(data)
			if err := os.Rename(path+".old", filepath.Join(t.TempDir(), "saved")); err != nil {
				t.Fatal(err)
			}
			if z.validateSource(nil) == nil {
				t.Fatal("replacement accepted")
			}
			write([]byte("{}"))
			if _, err := approveBoundManual(preparedSnapshot(root), opts, front); err == nil {
				t.Fatal("invalid file approved")
			}
		})
	}
}

func TestDesktopIndependentScope(t *testing.T) {
	root, exe, id := jointNativeSample(t)
	home, app := os.Getenv("USERPROFILE"), os.Getenv("APPDATA")
	t.Setenv("PASEO_HOME", filepath.Join(home, ".paseo"))
	t.Setenv("T3CODE_HOME", filepath.Join(home, ".t3"))
	dirs := []string{filepath.Join(home, ".paseo"), filepath.Join(home, ".t3"), filepath.Join(app, "CindyGlobal"), filepath.Join(app, "Paseo"), filepath.Join(app, "t3code-v2")}
	for _, dir := range append(dirs, filepath.Join(root, "sqlite")) {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "sqlite", "state_5.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("CREATE TABLE threads(id TEXT,rollout_path TEXT)"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	opts := options{"delete_action": {"plan"}, "client": {"native"}, "engine": {"codex"}, "codex_home": {root}, "codex_bin": {exe}, "record_id": {id}}
	adapters := map[string]JointAdapter{"native": {Plan: DesktopJointPlan, Front: DesktopJointFront}}
	plan := func() doc {
		t.Helper()
		got, rc, handled := JointOperation([]string{"delete"}, opts, adapters)
		if !handled || (rc == 0) != (got.(doc)["goal_status"] == "ready") {
			t.Fatal(rc, got)
		}
		return got.(doc)
	}
	if err := os.Mkdir(filepath.Join(dirs[0], "agents"), 0700); err != nil {
		t.Fatal(err)
	}
	p := plan()
	if p["goal_status"] != "ready" {
		t.Fatal(p)
	}
	if got, rc, _ := JointOperation([]string{"operation", "status"}, options{"operation_id": {str(p["operation_id"])}}, adapters); rc != 0 || got.(doc)["goal_status"] != "ready" {
		t.Fatal(got)
	}
	for _, dir := range dirs {
		put(t, filepath.Join(dir, "recovery.json"), doc{"unknown": true})
	}
	adapters["native"] = JointAdapter{Plan: func(options) (doc, error) {
		t.Fatal("built Desktop images despite a blocking profile")
		return nil, unproven
	}, Front: DesktopJointFront}
	b := plan()
	if b["preflight_stage"] != "frontend_protection" || b["goal_status"] != "blocked" || b["mutation_started"] != false || b["counts"].(doc)["action_count"] != 0 || len(b["blockers"].([]doc)) != len(dirs) {
		t.Fatal(b)
	}
	evidence, _ := b["request_evidence"].(doc)
	review := inspectProtection(opts, []doc{{"native_thread_id": id}}, root)
	scope := str(review["frontend_scope_sha256"])
	if len(scope) != 64 || evidence["frontend_scope_sha256"] != scope {
		t.Fatal("inventory and refusal do not identify the same discovery scope")
	}
	// An absent location can be redirected without changing one blocker.
	t.Run("redirected missing location", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "another-config"))
		other := plan()
		if len(other["blockers"].([]doc)) != len(dirs) || other["request_evidence"].(doc)["frontend_scope_sha256"] == scope {
			t.Fatal("redirection with identical blocker counts was invisible")
		}
	})
	if evidence["record_ids_sha256"] != sha([]byte(id)) || evidence["record_count"] != 1 || evidence["authorizes_delete"] != false ||
		evidence["store_identity"] == nil || evidence["database_identity"] == nil || evidence["binary_identity"] == nil || b["plan_sha256"] != nil {
		t.Fatal("anonymous or authoritative early refusal", b)
	}
	opts["record_id"] = []string{id, desktopB}
	a := plan()["request_evidence"].(doc)
	opts["record_id"] = []string{desktopB, id}
	if !same(a, plan()["request_evidence"]) || a["record_ids_sha256"] == evidence["record_ids_sha256"] || a["record_count"] != 2 {
		t.Fatal("request digest does not bind the exact set")
	}
	opts["record_id"] = []string{id}
	scopes := map[string]bool{}
	for _, block := range b["blockers"].([]doc) {
		if block["blocker_code"] != "frontend_store_unqualified" {
			t.Fatal(block)
		}
		if str(block["source_kind"]) == "" {
			t.Fatal(block)
		}
		scopes[str(block["scope"])] = true
	}
	for _, dir := range dirs {
		if !scopes[dir] {
			t.Fatal("missing blocker", dir)
		}
	}
	got, rc, _ := JointOperation([]string{"operation", "status"}, options{"operation_id": {str(p["operation_id"])}}, adapters)
	if rc == 0 || got.(doc)["mutation_started"] != false {
		t.Fatal(got)
	}
}

func TestSharedToolsCannotHideAnotherProvider(t *testing.T) {
	isolatedOperationHome(t)
	home := os.Getenv("USERPROFILE")
	tools := filepath.Join(os.Getenv("APPDATA"), "Cindy", "shared-system-skills")
	put(t, filepath.Join(tools, "herdr", "session.json"), doc{"pane": "history"})
	t.Setenv("XDG_CONFIG_HOME", tools)
	_, _, err := desktopProtection(nil, home, os.Getenv("CODEX_HOME"), nil)
	var obstacles frontendObstacles
	if !errors.As(err, &obstacles) || len(obstacles) < 2 {
		t.Fatalf("overlapping sources must block shared tools exception: %v", err)
	}
}

func TestDesktopEmptyNamespaces(t *testing.T) {
	root, exe, id := jointNativeSample(t)
	home, app := os.Getenv("USERPROFILE"), os.Getenv("APPDATA")
	t.Setenv("PASEO_HOME", filepath.Join(home, ".paseo"))
	t.Setenv("T3CODE_HOME", filepath.Join(home, ".t3"))
	dirs := []string{filepath.Join(home, ".paseo", "agents"), filepath.Join(home, ".t3", "userdata"), filepath.Join(app, "CindyGlobal", "codex-accounts"), filepath.Join(app, "Paseo", "IndexedDB"), filepath.Join(app, "t3code-v2", "Local Storage")}
	for _, path := range dirs {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	front := frontendApproval{"native", filepath.Join(root, "sqlite"), "fixture", nil}
	p, err := approveBoundManual(preparedSnapshot(root), options{"codex_home": {root}, "codex_bin": {exe}, "thread_id": {id}}, front)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := hostfs.DecodeJSON([]byte(canonical(p.proof.wire())))
	if err != nil {
		t.Fatal(err)
	}
	z, err := frozenProof(raw.(doc))
	if err != nil || len(z.vacant) != len(dirs) {
		t.Fatal(err, z.vacant)
	}
	z.frontend = front
	release, _, err := guardJointTransaction(&z, nil)
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer release()
		for _, dir := range dirs {
			for _, parent := range []string{dir, filepath.Dir(dir)} {
				if os.WriteFile(filepath.Join(parent, "new.db"), nil, 0600) == nil {
					t.Fatal("unprotected", parent)
				}
			}
			if os.Rename(dir, dir+".old") == nil {
				t.Fatal("moved under lease", dir)
			}
		}
		if err := z.validateSource(nil); err != nil {
			t.Fatal(err)
		}
	}()
	if err := z.validateSource(nil); err != nil {
		t.Fatal(err)
	}
	dir := dirs[0]
	if err := os.Rename(dir, dir+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dir + ".old"); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(z.validateSource(nil), changed) {
		t.Fatal("same-name replacement accepted")
	}
	put(t, filepath.Join(dir, "agent.json"), doc{"nativeHandle": id})
	if _, _, err := desktopProtection(nil, home, os.Getenv("CODEX_HOME"), nil); err == nil {
		t.Fatal("populated registry accepted")
	}
}

func TestDesktopRejectsRedirectedNamespace(t *testing.T) {
	for _, kind := range []string{"junction", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			isolatedOperationHome(t)
			home := t.TempDir()
			t.Setenv("PASEO_HOME", filepath.Join(home, ".paseo"))
			profile := filepath.Join(home, ".paseo")
			if err := os.Mkdir(profile, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(home, "other"), 0700); err != nil {
				t.Fatal(err)
			}
			if kind == "junction" {
				cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"), "/d", "/c", "mklink", "/J", "agents", `..\other`)
				cmd.Dir = profile
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatal(string(out), err)
				}
			} else if err := os.Symlink(filepath.Join(home, "other"), filepath.Join(profile, "agents")); err != nil {
				t.Skipf("symlink unsupported: %v", err)
			}
			_, _, err := desktopProtection(nil, home, os.Getenv("CODEX_HOME"), nil)
			var blocks frontendObstacles
			if !errors.As(err, &blocks) || len(blocks) != 1 || blocks[0].source.Path != profile {
				t.Fatal("redirected empty namespace accepted", err)
			}
		})
	}
}

func TestDesktopAllProfilesEmpty(t *testing.T) {
	root, exe, id := jointNativeSample(t)
	home := t.TempDir()
	for _, k := range []string{"USERPROFILE", "HOME", "XDG_DATA_HOME", "XDG_CONFIG_HOME", "APPDATA"} {
		t.Setenv(k, home)
	}
	t.Setenv("PASEO_HOME", filepath.Join(home, ".paseo"))
	t.Setenv("T3CODE_HOME", filepath.Join(home, ".t3"))
	names := []string{".orca", "orca", ".t3", ".paseo", "T3 Code", "t3code-v2", "Paseo", "CindyGlobal", "Cindy", "CindyDev", "xdt-maker", "herdr", "herdr-dev"}
	for _, name := range names {
		if err := os.Mkdir(filepath.Join(home, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	inventory := inspectProtection(nil, []doc{{"native_thread_id": id}}, root)
	if inventory["status"] != "snapshot_only" || inventory["authorizes_delete"] != false || inventory["guardable_count"] != len(names) || inventory["absent_count"] != 0 {
		t.Fatal(inventory)
	}
	front := frontendApproval{"native", filepath.Join(root, "sqlite"), "fixture", nil}
	plan, err := approveBoundManual(preparedSnapshot(root), options{"codex_home": {root}, "codex_bin": {exe}, "thread_id": {id}}, front)
	if err != nil {
		t.Fatal(err)
	}
	value, err := hostfs.DecodeJSON([]byte(canonical(plan.proof.wire())))
	if err != nil {
		t.Fatal(err)
	}
	w := value.(doc)
	z, err := frozenProof(w)
	if err != nil || z.protected == nil || len(z.protected) != 0 || len(z.vacant) != len(names) {
		t.Fatal(err)
	}
	z.frontend = front
	release, _, err := guardJointTransaction(&z, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for _, name := range names {
		if os.WriteFile(filepath.Join(home, name, "new"), nil, 0600) == nil {
			t.Fatal("unprotected source", name)
		}
	}
	delete(w, "vacant_frontend_directories")
	if _, err = frozenProof(w); err == nil {
		t.Fatal("empty proof accepted")
	}
}
