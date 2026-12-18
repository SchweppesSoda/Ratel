package native

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func jointNativeSample(t *testing.T) (string, string, string) {
	t.Helper()
	// The synthetic Desktop and provider have no live processes.
	previous, previousCindy := targetClosure, cindyTargetClosure
	targetClosure = func(string, int) error { return nil }
	cindyTargetClosure = targetClosure
	t.Cleanup(func() { targetClosure, cindyTargetClosure = previous, previousCindy })
	root, err := legacy.PhysicalPath(isolatedOperationHome(t))
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	exe := filepath.Join(tmp, "provider.exe")
	if e := os.WriteFile(exe, []byte("test image"), 0600); e != nil {
		t.Fatal(e)
	}
	const member = "74cc5d50-93b2-4c7e-8f4a-0cf170812655"
	db, e := sql.Open("sqlite", filepath.Join(root, "state_5.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(root, "sessions", member+".jsonl")
	put(t, path, doc{"type": "session_meta", "payload": doc{"id": member, "cwd": root, "source": "cli"}})
	if _, e = db.Exec("CREATE TABLE threads(id TEXT PRIMARY KEY,rollout_path TEXT,source TEXT,archived INTEGER,cwd TEXT); CREATE TABLE thread_spawn_edges(parent_thread_id TEXT,child_thread_id TEXT); INSERT INTO threads VALUES(?,?,?,0,?)", member, path, "cli", root); e != nil {
		t.Fatal(e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	return root, exe, member
}

func TestJointParentAuthorization(t *testing.T) {
	root, exe, member := jointNativeSample(t)
	profile := filepath.Join(os.Getenv("APPDATA"), "Cindy")
	if e := os.Mkdir(profile, 0700); e != nil {
		t.Fatal(e)
	}
	export := filepath.Join(t.TempDir(), "review.json")
	o := options{"delete_action": {"plan"}, "client": {"cindy"}, "engine": {"codex"}, "codex_bin": {exe}, "record_id": {"A", member},
		"cindy_root": {profile}, "cindy_db": {filepath.Join(profile, "cindy.db")}, "cindy_codex_home": {root}, "out": {export}}
	frontCalls := 0
	adapter := JointAdapter{
		Plan: func(o options) (doc, error) {
			return doc{"profile": profile, "native_root": root, "native_ids": []string{member}, "record_ids": o["record_id"], "actions": []doc{{"kind": "delete_frontend_session", "action_id": "front:A"}}}, nil
		},
		Front: func(verb string, p doc, runNative func() error) (doc, error) {
			frontCalls++
			if verb == "apply" || runNative != nil {
				t.Fatal("an unauthorized request reached the frontend writer")
			}
			return doc{"goal_status": "ready", "modified": false, "mutation_started": false}, nil
		},
	}
	adapters := map[string]JointAdapter{"cindy": adapter}
	t.Run("backup review cannot use a one-step run", func(t *testing.T) {
		run := options{"delete_action": {"run"}, "clients_closed": {"true"}, "yes": {"true"}, "cindy_migration_backups": {"true"}}
		for k, v := range o {
			if k != "delete_action" {
				run[k] = v
			}
		}
		stop := JointAdapter{Plan: func(options) (doc, error) { t.Fatal("unexpected planning"); return nil, nil }}
		got, rc, ok := JointOperation([]string{"delete"}, run, map[string]JointAdapter{"cindy": stop})
		if !ok || rc == 0 || got.(doc)["mutation_started"] != false {
			t.Fatal(got)
		}
	})
	result, rc, ok := JointOperation([]string{"delete"}, o, adapters)
	if rc != 0 || !ok {
		t.Fatal(result)
	}
	p, e := legacy.ReadPlan(export)
	if e != nil {
		t.Fatal(e)
	}
	id := str(p["operation_id"])
	original, n, e := readJoint(id, "cindy", export, nil)
	if e != nil || original["plan_sha256"] != p["plan_sha256"] {
		t.Fatal(e)
	}
	if _, _, e = ApprovedTree(n.doc); e == nil {
		t.Fatal("detached native plan accepted")
	}
	if _, _, e = buildTopDelete(root, exe, []string{member}, id, export, []string{"codex"}); e == nil {
		t.Fatal("ordinary native delete bypassed Cindy protection")
	}
	if _, _, e = readJoint(id, "paseo", export, nil); e == nil {
		t.Fatal("accepted a different frontend")
	}
	t.Run("companion dependency", func(t *testing.T) {
		extended := shallow(original)
		extra := doc{"mutation_family": "delete_magpie_records", "child_operation_id": id + "-3", "depends_on": []any{id + "-1", id + "-2"}}
		extended["child_batches"] = append(original["child_batches"].([]any), extra)
		extended["magpie_evidence"] = doc{"schema_version": "ratel.magpie-companion.v1"}
		derive := func() (doc, error) {
			h, err := legacy.PlanHash(extended)
			if err != nil {
				t.Fatal(err)
			}
			extended["plan_sha256"] = h
			return legacy.JointFrontendChild(extended, "cindy", "cindy_joint_database")
		}
		child, err := derive()
		if err != nil || child["parent_sha256"] != extended["plan_sha256"] || child["operation_id"] != id+"-2" || len(child["actions"].([]any)) != 1 {
			t.Fatal(child, err)
		}
		extra["depends_on"] = []any{id + "-1"}
		if _, err = derive(); err == nil {
			t.Fatal("accepted a companion without the frontend prerequisite")
		}
	})
	query := options{"operation_id": {id}}
	if value, rc, ok := JointOperation([]string{"operation", "status"}, query, adapters); !ok || rc != 0 || value.(doc)["goal_status"] != "ready" {
		t.Fatal(rc, value)
	}
	args := options{"delete_action": {"apply"}, "operation_id": {id}, "plan": {export}, "authorized_plan_sha256": {str(n.doc["plan_sha256"])}, "clients_closed": {"true"}}
	reject := func() {
		t.Helper()
		if _, rc, ok := JointOperation([]string{"delete"}, args, adapters); !ok || rc == 0 || frontCalls != 1 {
			t.Fatal("invalid joint input reached writer", rc, frontCalls)
		}
	}
	reject()
	args["authorized_plan_sha256"] = []string{str(p["plan_sha256"])}
	delete(args, "clients_closed")
	reject()
	args["clients_closed"] = []string{"true"}
	args["cindy_migration_backups"] = []string{"true"}
	reject()
	delete(args, "cindy_migration_backups")
	args["magpie_bindings"] = []string{filepath.Join(profile, "extra.json")}
	reject()
	delete(args, "magpie_bindings")
	args["record_id"] = []string{"B"}
	reject()
	delete(args, "record_id")
	p["scope"].(doc)["record_ids"] = []string{"B"}
	p["plan_sha256"], e = legacy.PlanHash(p)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(export, []byte(canonical(p)), 0600); e != nil {
		t.Fatal(e)
	}
	reject()
	if _, _, e = readJoint(id, "cindy", "", nil); e != nil {
		t.Fatal(e)
	}
	release, _, e := guardJointTransaction(&n.proof, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(filepath.Join(os.Getenv("APPDATA"), "CindyDev"), 0700); e == nil {
		release()
		t.Fatal("could create a second Cindy profile during dispatch")
	}
	if e := n.proof.validateSource(options{}); e != nil {
		release()
		t.Fatal(e)
	}
	release()
	if e = os.Mkdir(filepath.Join(os.Getenv("APPDATA"), "CindyDev"), 0700); e != nil {
		t.Fatal(e)
	}
	if e = n.proof.validateSource(options{}); e == nil {
		t.Fatal("an independent frontend appeared after approval")
	}
}

func TestJointInvalidCompletion(t *testing.T) {
	p := doc{"child_batches": []any{doc{}, doc{}}}
	good := doc{"goal_status": "complete", "modified": true, "mutation_started": true}
	for _, bad := range []doc{
		{"goal_status": "complete", "modified": true, "mutation_started": true, "blockers": "invalid"},
		{"goal_status": "complete", "modified": true, "mutation_started": true, "blockers": []any{nil}},
		{"goal_status": "complete", "modified": true, "mutation_started": "true"},
	} {
		got, rc, _ := jointResult(p, "verify", readChildFact(good), readChildFact(bad), nil)
		d := got.(doc)
		if rc == 0 || d["goal_status"] != "unknown" || d["goal_satisfied"] != false || d["batches"].([]doc)[1]["status"] == "complete" || len(d["blockers"].([]any)) == 0 {
			t.Fatal(d)
		}
	}
}

func TestNativeProtectionRejectsRedirectedEmptyPath(t *testing.T) {
	root, exe, id := jointNativeSample(t)
	t.Setenv("PASEO_HOME", filepath.Join(os.Getenv("USERPROFILE"), "prior"))
	p, err := approveManual(preparedSnapshot(root), options{"thread_id": {id}, "codex_home": {root}, "codex_bin": {exe}})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PASEO_HOME", filepath.Join(os.Getenv("USERPROFILE"), "new"))
	if err := p.proof.validateSource(nil); err == nil {
		t.Fatal("new recovery path was never reserved")
	}
}

func TestJointHistoricalBatchCommitment(t *testing.T) {
	for _, client := range []string{"paseo", "t3code"} {
		t.Run(client, func(t *testing.T) {
			root, exe, member := jointNativeSample(t)
			profile := t.TempDir()
			family := "delete_" + client + "_frontend"
			o := options{"client": {client}, "engine": {"codex"}, "codex_bin": {exe}, "record_id": {"A"},
				client + "_bindings": {filepath.Join(profile, "bindings.json")}}
			adapter := JointAdapter{Plan: func(o options) (doc, error) {
				return doc{"profile": profile, "native_root": root, "native_ids": []string{member},
					"record_ids": o["record_id"], "actions": []doc{{"kind": family, "action_id": "front:A"}}}, nil
			}}
			p, err := newJoint(o, client, adapter)
			if err != nil {
				t.Fatal(err)
			}
			id := str(p["operation_id"])
			b := p["child_batches"].([]doc)[1]
			if b["mutation_family"] != family {
				t.Fatal("new plan lost its frontend family")
			}
			publish := func() {
				t.Helper()
				p["plan_sha256"], err = legacy.PlanHash(p)
				if err != nil {
					t.Fatal(err)
				}
				put(t, str(p["plan_path"]), p)
			}
			b["mutation_family"] = "delete_frontend_session"
			b["batch_id"] = str(b["storage_id"]) + ":delete_frontend_session:" + profile
			publish()
			original, _, err := readJoint(id, client, "", nil)
			if err != nil || original["plan_sha256"] != p["plan_sha256"] {
				t.Fatal("historical commitment rejected", err)
			}
			b["action_ids"] = []string{"front:B"}
			publish()
			if _, _, err := readJoint(id, client, "", nil); err == nil {
				t.Fatal("historical batch expanded the approved selection")
			}
		})
	}
}

func TestJointResultRetainsCompletedChild(t *testing.T) {
	p := doc{"operation_id": "joint-test", "child_batches": []any{doc{"child_operation_id": "joint-test-1"}, doc{"child_operation_id": "joint-test-2"}}}
	one := doc{"goal_status": "complete", "modified": true, "mutation_started": true}
	two := doc{"goal_status": "unknown", "modified": false, "mutation_started": false}
	for _, verb := range []string{"status", "verify", "apply"} {
		result, rc, _ := jointResult(p, verb, readChildFact(one), readChildFact(two), unproven)
		d := result.(doc)
		if rc == 0 || d["goal_status"] != "unknown" || d["modified"] != true || d["mutation_started"] != true || d["batches"].([]doc)[0]["status"] != "complete" {
			t.Fatal(verb, d)
		}
	}
}
