package skillmgr

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

type fixture struct {
	dir, repo, config, one, two, src string
	o                                options
}

func fixtureAt(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	repo := filepath.Join(dir, "source")
	f := &fixture{dir: dir, repo: repo, config: filepath.Join(repo, "config", "skill-targets.yaml"), one: filepath.Join(dir, "consumer"), two: filepath.Join(dir, "项目", "skills"), src: filepath.Join(repo, "skills", "sample"), o: options{"repo_root": {repo}, "target": {"codex"}, "skill": {"sample"}, "format": {"json"}}}
	t.Setenv("WORK_SKILLS_STATE_DIR", filepath.Join(dir, "state"))
	t.Setenv("LOCAL_AGENT_MANAGER_LOCK_DIR", filepath.Join(dir, "locks"))
	put(t, filepath.Join(f.src, "SKILL.md"), "---\nname: sample\ndescription: Synthetic test skill\n---\n# sample\n")
	for _, p := range []string{f.one, filepath.Dir(f.two)} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	return f
}
func (f *fixture) configV3(t *testing.T) {
	t.Helper()
	posix := document{"windows": "junction", "posix": "symlink", "unmanagedLinks": "preserve"}
	primary := document{"root": f.one, "label": "One", "linkPolicy": posix, "delivery": "dedicated", "priority": 100}
	project := document{"root": f.two, "label": "Two", "linkPolicy": posix, "delivery": "dedicated", "priority": 90, "projectRoot": filepath.Dir(f.two), "includeSkills": []string{"sample"}}
	adapter := document{"label": "Codex", "consumerIds": []string{"codex"}, "consumerDetection": "codex", "priority": 1, "mountPointIds": []string{"one", "two"}, "discoveryRoots": []document{{"mountPointId": "one", "role": "primary", "priority": 100}, {"mountPointId": "two", "role": "primary", "priority": 90}}, "nativeVerification": "verified", "management": document{"status": "confirmed", "manageByDefault": true, "createWhenAbsent": false}, "linkSupport": document{"status": "verified", "evidence": document{"sourceUrl": "https://example.invalid", "sourceLevel": "source-code", "verifiedVersion": "fixture", "verifiedOn": "2026-08-03"}}}
	consumer := document{"label": "Codex", "detector": document{"mode": "any", "paths": []string{f.src}}, "status": "confirmed", "verification": document{"status": "verified", "instructions": "Use a fixture."}}
	config := document{"version": 3, "mountPoints": document{"one": primary, "two": project}, "consumers": document{"codex": consumer}, "adapters": document{"codex": adapter}}
	b, e := json.Marshal(config)
	if e != nil {
		t.Fatal(e)
	}
	put(t, f.config, string(b))
}
func call(t *testing.T, verb string, o options, code int) document {
	t.Helper()
	r, c := Run([]string{"skills", verb}, o)
	if c != code {
		t.Fatalf("skills %s: code %d want %d, %#v", verb, c, code, r)
	}
	return object(asJSON(r))
}
func with(o options, k string, v ...string) options {
	r := options{}
	for key, val := range o {
		r[key] = val
	}
	r[k] = v
	return r
}

func fixtureLink(t *testing.T, f *fixture, root string) string {
	t.Helper()
	path := filepath.Join(root, "sample")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := createLink(f.src, path); err != nil {
		t.Fatal(err)
	}
	return path
}

func checkpoint(t *testing.T, path, kind, state string) document {
	t.Helper()
	seen, err := stepIdentity(kind, path)
	if err != nil {
		t.Fatal(err)
	}
	step := document{"path": path, "action": kind, "state": state}
	if state == "confirmed" {
		step["after"] = seen
	} else {
		step["before"] = seen
	}
	return step
}

// Reproduce an interrupted deployment using the last writer's durable format.
func interrupted(t *testing.T, f *fixture, steps document) (options, string) {
	t.Helper()
	src, err := sourceOf(f.o)
	if err != nil {
		t.Fatal(err)
	}
	m, err := src.manifest()
	if err != nil {
		t.Fatal(err)
	}
	id, token := strings.Repeat("a", 32), strings.Repeat("b", 32)
	pm := document{"lockToken": token, "resources": []string{f.one, f.two}, "manifest": m, "steps": steps}
	journal := document{"id": id, "repoId": m["repoId"], "status": "running", "originalManifest": m, "projectMigration": pm}
	path := filepath.Join(src.state, "transactions", id+".json")
	if err = atomic(path, journal); err != nil {
		t.Fatal(err)
	}
	if err = atomic(filepath.Join(src.state, "apply.lock"), document{"token": token}); err != nil {
		t.Fatal(err)
	}
	return options{"repo_root": {f.repo}, "transaction": {id}}, path
}

func TestRecoverHistoricalLinks(t *testing.T) {
	f := fixtureAt(t)
	f.configV3(t)
	keeper := filepath.Join(f.one, "keep.bin")
	put(t, keeper, "neighbor")
	joined := fixtureLink(t, f, f.one)
	second := fixtureLink(t, f, f.two)
	steps := document{
		"first": checkpoint(t, second, "CREATE_LINK", "confirmed"),
		"later": checkpoint(t, joined, "UNMOUNT_SKILL", "pending"),
	}
	o, journal := interrupted(t, f, steps)
	clientCall(t, "verify", with(with(f.o, "confirm_native_check", "true"), "verified_version", "fixture"), 3)
	receipt := call(t, "recover", o, 0)
	states := map[string]string{}
	for _, v := range receipt["steps"].([]any) {
		d := object(v)
		states[textValue(d["action"])] = textValue(d["result"])
	}
	if states["CREATE_LINK"] != "completed" || states["UNMOUNT_SKILL"] != "not_started" {
		t.Fatalf("recovery: %#v", states)
	}
	original, e := os.ReadFile(journal)
	if e != nil {
		t.Fatal(e)
	}
	d, e := readJSON(journal)
	if e != nil {
		t.Fatal(e)
	}
	steps = object(object(d["projectMigration"])["steps"])
	for _, v := range steps {
		if object(v)["state"] == "pending" {
			object(v)["state"] = "started"
			break
		}
	}
	if e := atomic(journal, d); e != nil {
		t.Fatal(e)
	}
	unknown := call(t, "recover", o, 4)
	if unknown["status"] != "unknown" {
		t.Fatal(unknown)
	}
	call(t, "recover", with(with(o, "yes", "true"), "plan_id", textValue(receipt["planId"])), 3)
	if e := os.WriteFile(journal, original, 0600); e != nil {
		t.Fatal(e)
	}
	release, err := locks([]string{f.one})
	if err != nil {
		t.Fatal(err)
	}
	call(t, "recover", with(with(o, "yes", "true"), "plan_id", textValue(receipt["planId"])), 3)
	release()
	receipt = call(t, "recover", o, 0)
	settled := call(t, "recover", with(with(o, "yes", "true"), "plan_id", textValue(receipt["planId"])), 0)
	if settled["status"] != "reconciled" {
		t.Fatal(settled)
	}
	if !direct(joined, f.src) || !direct(filepath.Join(f.two, "sample"), f.src) {
		t.Fatal("recovery changed physical links")
	}
	data, e := os.ReadFile(keeper)
	if e != nil || string(data) != "neighbor" {
		t.Fatal("neighbor changed")
	}
}

func TestIndependentCopiesAndAudit(t *testing.T) {
	f := fixtureAt(t)
	dst := filepath.Join(f.one, "collection", "different-folder")
	f.configV3(t)
	wanted, e := os.ReadFile(filepath.Join(f.src, "SKILL.md"))
	if e != nil {
		t.Fatal(e)
	}
	put(t, filepath.Join(dst, "SKILL.md"), string(wanted))
	o := with(with(f.o, "project", f.dir), "name", "sample")
	compare := func(want string) {
		r := call(t, "explain", o, 0)
		pairs := r["relationships"].([]any)
		if len(pairs) != 1 || object(pairs[0])["kind"] != want {
			t.Fatal(r)
		}
	}
	compare("identical_copy")
	if e := os.Mkdir(filepath.Join(dst, "empty"), 0700); e != nil {
		t.Fatal(e)
	}
	compare("different_content")
	call(t, "audit", f.o, 0)
	put(t, filepath.Join(f.src, "SKILL.md"), strings.Replace(string(wanted), "# sample", "[file](references/missing.md)", 1))
	r := call(t, "audit", f.o, 3)
	if object(r["issues"].([]any)[0])["code"] != "REFERENCE_MISSING" {
		t.Fatal(r)
	}
}
