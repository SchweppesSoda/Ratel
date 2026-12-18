package frontrecords

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"golang.org/x/sys/windows"
)

const (
	paseoA = "11111111-1111-4111-8111-111111111111"
	paseoB = "22222222-2222-4222-8222-222222222222"
	codexA = "aaaaaaaa-3333-4333-8333-333333333333"
	codexB = "bbbbbbbb-4444-4444-8444-444444444444"
)

type paseoFixture struct {
	o                                    options
	root, a, b, native, binary, manifest string
}

func paseoTestWrite(t *testing.T, path string, value any) {
	t.Helper()
	data, e := json.Marshal(value)
	if e == nil {
		e = os.WriteFile(path, data, 0600)
	}
	if e != nil {
		t.Fatal(e)
	}
}

func paseoTestAgent(id, native, cwd string) doc {
	return doc{"id": id, "provider": "codex", "cwd": cwd, "createdAt": "2026-10-03", "updatedAt": "2026-10-03",
		"labels": doc{}, "config": doc{}, "lastStatus": "closed", "title": "PRIVATE_TITLE",
		"persistence": doc{"provider": "codex", "sessionId": native, "nativeHandle": native,
			"metadata": doc{"cwd": cwd, "asyncQuestions": doc{"key": "PRIVATE_METADATA"}}},
		"runtimeInfo": doc{"provider": "codex", "sessionId": native}}
}

func newPaseoFixture(t *testing.T) paseoFixture {
	t.Helper()
	base := t.TempDir()
	root, native, co := filepath.Join(base, "front"), filepath.Join(base, "native"), filepath.Join(base, "r")
	dir := filepath.Join(root, "agents")
	for _, path := range []string{dir, native, filepath.Join(co, ".agent-manager-state", "plans")} {
		if e := os.MkdirAll(path, 0700); e != nil {
			t.Fatal(e)
		}
	}
	t.Setenv("RATEL_CHECKOUT", co)
	t.Setenv("PASEO_SERVER_ID", "test")
	t.Setenv("APPDATA", filepath.Join(base, "apps"))
	t.Setenv("HOME", base)
	t.Setenv("USERPROFILE", base)
	t.Setenv("PI_SESSION_FILE", "")
	bin, runtime := filepath.Join(base, "provider.exe"), filepath.Join(base, "runtime.exe")
	for path, value := range map[string]string{filepath.Join(co, "go.mod"): "module github.com/SchweppesSoda/Ratel\n",
		filepath.Join(root, "server-id"): "test\n", bin: "codex", runtime: "frontend"} {
		if e := os.WriteFile(path, []byte(value), 0600); e != nil {
			t.Fatal(e)
		}
	}
	stores := []doc{}
	for id, record := range map[string]string{paseoA: codexA, paseoB: codexB} {
		paseoTestWrite(t, filepath.Join(dir, id+".json"), paseoTestAgent(id, record, base))
		paseoTestWrite(t, filepath.Join(native, record), record)
		stores = append(stores, doc{"agent_id": id, "root": native, "engine": "codex", "codex_binary": bin})
	}
	manifest := filepath.Join(base, "binding.json")
	paseoTestWrite(t, manifest, doc{"schema_version": "larj.paseo-bindings.v1", "profile_root": root, "server_id": "test",
		"runtime_binaries": []string{runtime}, "native_stores": stores, "desktop_profiles": []doc{}})
	o := options{"client": {"paseo"}, "record_id": {paseoA}, "engine": {"codex"}, "codex_bin": {bin}, "paseo_bindings": {manifest}}
	return paseoFixture{o, root, filepath.Join(dir, paseoA+".json"), filepath.Join(dir, paseoB+".json"), native, bin, manifest}
}

func (f *paseoFixture) provider(t *testing.T, engine string) (string, string) {
	t.Helper()
	base := filepath.Dir(f.root)
	home := filepath.Join(base, "independent-agent-home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	bin := f.binary
	runtimes := []string{filepath.Join(base, "runtime.exe")}
	config := doc{"command": []string{bin}, "env": doc{"CLAUDE_CONFIG_DIR": f.native}}
	switch engine {
	case "pi":
		config["env"] = doc{"PI_CODING_AGENT_DIR": home, "PI_CODING_AGENT_SESSION_DIR": f.native}
	case "antigravity":
		f.native = filepath.Join(home, ".gemini", "antigravity-cli")
		if err := os.MkdirAll(f.native, 0700); err != nil {
			t.Fatal(err)
		}
		bin = filepath.Join(base, "agy.exe")
		paseoTestWrite(t, bin, "synthetic provider")
		config = doc{"command": []string{bin, "acp", "--disable-telemetry"}, "env": doc{"HOME": home, "USERPROFILE": home}}
		runtimes = append(runtimes, bin)
	}
	var stores []doc
	for id, native := range map[string]string{paseoA: codexA, paseoB: codexB} {
		row := paseoTestAgent(id, native, base)
		row["provider"] = engine
		obj(row["runtimeInfo"])["provider"] = engine
		obj(row["persistence"])["provider"] = engine
		store := doc{"agent_id": id, "engine": engine, "root": f.native}
		file := filepath.Join(f.native, native+".jsonl")
		switch engine {
		case "pi":
			store["agent_dir"] = home
			obj(row["persistence"])["nativeHandle"] = file
			paseoTestWrite(t, file, doc{"type": "session", "version": 3, "id": native, "cwd": base})
		case "antigravity":
			store["native_layout"], store["cli_binary"], store["cli_user_home"] = "cli", bin, home
			handle := `plugin:{"version":1,"data":{"conversationId":"` + native + `"}}`
			row["persistence"] = doc{"provider": engine, "sessionId": handle}
			obj(row["runtimeInfo"])["sessionId"] = handle
			paseoTestWrite(t, file, native)
		default:
			paseoTestWrite(t, file, doc{"type": "user", "sessionId": native, "cwd": base})
		}
		paseoTestWrite(t, filepath.Join(f.root, "agents", id+".json"), row)
		stores = append(stores, store)
	}
	paseoTestWrite(t, f.manifest, doc{"schema_version": "larj.paseo-bindings.v1", "profile_root": f.root, "server_id": "test",
		"runtime_binaries": runtimes, "native_stores": stores, "desktop_profiles": []doc{}})
	paseoTestWrite(t, filepath.Join(f.root, "config.json"), doc{"version": 1, "agents": doc{"providers": doc{engine: config}}})
	delete(f.o, "codex_bin")
	f.o["engine"] = []string{engine}
	return home, bin
}

func TestPaseoJointProviders(t *testing.T) {
	for _, engine := range []string{"claude", "pi", "antigravity"} {
		t.Run(engine, func(t *testing.T) {
			f := newPaseoFixture(t)
			home, bin := f.provider(t, engine)
			p := f.plan(t)
			w := obj(p["frontend"])
			if w["engine"] != engine || w["native_root"] != f.native || w[engine+"_bin"] != bin || engine == "pi" && w["pi_agent_dir"] != home {
				t.Fatal("provider identity mismatch", w)
			}
			keeper := filepath.Join(f.native, codexB+".jsonl")
			before, err := os.ReadFile(keeper)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(f.native, codexA+".jsonl")); err != nil {
				t.Fatal(err)
			}
			r, err := PaseoJointFront("verify", p, nil)
			if err != nil || r["goal_status"] != "ready" {
				t.Fatal("native complete, frontend pending", r, err)
			}
			count := 0
			for _, verb := range []string{"apply", "verify", "apply"} {
				r, err := PaseoJointFront(verb, p, func() error {
					count++
					if engine == "antigravity" {
						file, err := offlineHandle(bin, windows.GENERIC_READ, 0, false)
						if err != nil {
							return err
						}
						return file.Close()
					}
					if os.WriteFile(bin, []byte("replaced"), 0600) == nil {
						return errors.New("provider binary lease lost")
					}
					return nil
				})
				if err != nil || r["goal_status"] != "complete" || count != 1 {
					t.Fatal(verb, r, err, count)
				}
			}
			if data, err := os.ReadFile(keeper); err != nil || string(data) != string(before) {
				t.Fatal("keeper changed", err)
			}
		})
	}
}

func TestPaseoJointProviderDrift(t *testing.T) {
	for _, kind := range []string{"pi-header", "pi-path", "pi-home", "claude-home", "antigravity-home", "antigravity-envelope"} {
		t.Run(kind, func(t *testing.T) {
			engine, _, _ := strings.Cut(kind, "-")
			f := newPaseoFixture(t)
			home, _ := f.provider(t, engine)
			data, err := os.ReadFile(f.a)
			if err != nil {
				t.Fatal(err)
			}
			var a doc
			if err := json.Unmarshal(data, &a); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "pi-header":
				paseoTestWrite(t, filepath.Join(f.native, codexA+".jsonl"), doc{"type": "session", "id": codexB, "cwd": f.root})
			case "pi-path":
				a["launchEnv"] = doc{"pi_coding_agent_session_dir": home}
			case "pi-home":
				a["launchEnv"] = doc{"PI_CODING_AGENT_DIR": f.native}
			case "claude-home":
				a["launchEnv"] = doc{"CLAUDE_CONFIG_DIR": home}
			case "antigravity-home":
				a["launchEnv"] = doc{"USERPROFILE": f.native}
			case "antigravity-envelope":
				obj(a["runtimeInfo"])["sessionId"] = codexA
			}
			paseoTestWrite(t, f.a, a)
			if _, err := PaseoJointPlan(f.o); err == nil {
				t.Fatal("conflicting binding accepted")
			}
		})
	}
}

func (f paseoFixture) plan(t *testing.T) doc {
	t.Helper()
	w, e := PaseoJointPlan(f.o)
	if e != nil {
		t.Fatal(e)
	}
	if !sameJSON(w["native_ids"], []string{codexA}) || !sameJSON(w["record_ids"], []string{paseoA}) ||
		strings.Contains(string(python(w, false)), "PRIVATE_") {
		t.Fatal("inaccurate or overbroad proof")
	}
	id := "joint-paseo-test"
	path, e := legacy.PlanLocation(id, "")
	if e != nil {
		t.Fatal(e)
	}
	p := doc{"frontend": w, "operation_id": id, "plan_path": path, "selection": f.o}
	p["plan_sha256"], e = legacy.PlanHash(p)
	if e != nil {
		t.Fatal(e)
	}
	paseoTestWrite(t, path, p)
	p, e = legacy.ReadPlan(path)
	if e != nil {
		t.Fatal(e)
	}
	return p
}

func TestPaseoJointParentSelection(t *testing.T) {
	for key, other := range map[string]string{"client": "t3code", "engine": "pi", "record_id": paseoB} {
		t.Run(key, func(t *testing.T) {
			f := newPaseoFixture(t)
			p := f.plan(t)
			obj(p["selection"])[key] = []any{other}
			hash, err := legacy.PlanHash(p)
			if err != nil {
				t.Fatal(err)
			}
			p["plan_sha256"] = hash
			paseoTestWrite(t, text(p["plan_path"]), p)
			_, err = PaseoJointFront("apply", p, func() error { t.Fatal("mismatched selection dispatched"); return nil })
			if err == nil || err.Error() != "paseo_joint_selection_mismatch" {
				t.Fatal("inconsistent selection", err)
			}
			if _, err := legacy.LookupBatch(f.root, "joint-paseo-test-2"); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("child journal created for inconsistent parent", err)
			}
		})
	}
}

func TestPaseoJoint(t *testing.T) {
	f := newPaseoFixture(t)
	paseoTestWrite(t, filepath.Join(f.root, "config.json"), doc{"version": 1, "agents": doc{"providers": doc{"codex": doc{
		"command": []string{f.binary}, "env": doc{"CODEX_HOME": f.native},
	}}}})
	p := f.plan(t)
	if _, e := offlineWitness(f.o, paseoA, false); e == nil {
		t.Fatal("standalone operation accepted a native handle")
	}
	for _, verb := range []string{"status", "verify"} {
		r, e := PaseoJointFront(verb, p, nil)
		if e != nil || r["goal_status"] != "ready" || r["modified"] != false {
			t.Fatal(verb, r, e)
		}
	}
	if _, e := legacy.LookupBatch(f.root, "joint-paseo-test-2"); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("observation created a child journal", e)
	}
	calls := 0
	callback := func() error {
		calls++
		if _, e := os.Lstat(f.a); e != nil {
			return e
		}
		// A new registration, replacements and edits are all excluded
		// through the native confirmation window.
		for _, path := range []string{f.a, f.b, f.manifest, filepath.Join(f.root, "config.json"), filepath.Join(f.root, "agents", "new.json")} {
			if e := os.WriteFile(path, []byte("conflict"), 0600); e == nil {
				return errors.New("frontend changed during native callback: " + path)
			}
		}
		for _, path := range []string{f.root, f.native, filepath.Dir(f.a), f.a, f.b, f.manifest} {
			if e := os.Rename(path, path+".replaced"); e == nil {
				return errors.New("unprotected object during native dispatch: " + path)
			}
		}
		for _, name := range offlineMissing {
			if e := os.Mkdir(filepath.Join(f.root, name), 0700); e == nil {
				return errors.New("restoration source appeared during native dispatch: " + name)
			}
		}
		return os.Remove(filepath.Join(f.native, codexA))
	}
	for _, verb := range []string{"apply", "status", "verify", "apply"} {
		r, e := PaseoJointFront(verb, p, callback)
		if e != nil || r["goal_status"] != "complete" || r["modified"] != true || r["mutation_started"] != true || calls != 1 {
			t.Fatal(verb, r, e, calls)
		}
	}
	for _, path := range []string{f.a, filepath.Join(f.native, codexA), filepath.Join(f.root, "paseo.pid")} {
		if hostfs.NewProbe().Entry(path).Status != "missing" {
			t.Fatal("unexpected residue", path)
		}
	}
	if data, e := os.ReadFile(filepath.Join(f.native, codexB)); e != nil || string(data) != `"`+codexB+`"` {
		t.Fatal("native neighbor changed", e)
	}
	if err := os.Mkdir(filepath.Join(f.root, "schedules"), 0700); err != nil {
		t.Fatal(err)
	}
	checkHistory := func() {
		t.Helper()
		for _, verb := range []string{"status", "verify", "apply"} {
			r, err := PaseoJointFront(verb, p, callback)
			if err == nil || r["goal_status"] != "unknown" || r["previously_completed"] != true || r["modified"] != true || r["mutation_started"] != true || calls != 1 {
				t.Fatal("reopened frontend lost its historical completion", verb, r, err, calls)
			}
		}
	}
	checkHistory()
	cleanup := options{"root": {f.root}}
	preview, rc := legacy.Run([]string{"state", "cleanup"}, cleanup)
	if rc != 0 {
		t.Fatal(preview)
	}
	cleanup["apply"], cleanup["plan_sha256"] = []string{"true"}, []string{text(obj(preview)["plan_sha256"])}
	if result, rc := legacy.Run([]string{"state", "cleanup"}, cleanup); rc != 0 {
		t.Fatal(result)
	}
	j, err := legacy.LookupBatch(f.root, text(p["operation_id"])+"-2")
	if err != nil || j.Result != nil || j.Receipt["schema_version"] != "larj.agent-receipt.v1" {
		t.Fatal("expected a compact child receipt", err)
	}
	checkHistory()
	if e := os.Remove(text(p["plan_path"]) + ".paseo-commit"); e != nil {
		t.Fatal(e)
	}
	for _, verb := range []string{"verify", "status", "apply"} {
		r, e := PaseoJointFront(verb, p, callback)
		if e == nil || r["goal_status"] != "unknown" || r["previously_completed"] == true || r["modified"] != true || calls != 1 {
			t.Fatal("lost commit receipt", verb, r, e, calls)
		}
	}
}

func TestPaseoJointRemaining(t *testing.T) {
	f := newPaseoFixture(t)
	p := f.plan(t)
	// The native child already committed. Observing the remaining frontend
	// must not depend on re-reading a deleted native conversation.
	if err := os.Remove(filepath.Join(f.native, codexA)); err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"status", "verify"} {
		r, err := PaseoJointFront(verb, p, nil)
		if err != nil || r["goal_status"] != "ready" || r["mutation_started"] != false {
			t.Fatal(verb, r, err)
		}
	}
	r, err := PaseoJointFront("apply", p, func() error {
		if _, err := os.Lstat(filepath.Join(f.native, codexA)); !errors.Is(err, os.ErrNotExist) {
			return errors.New("native result unverified")
		}
		return nil
	})
	if err != nil || r["goal_status"] != "complete" {
		t.Fatal(r, err)
	}
	paseoTestWrite(t, f.b, paseoTestAgent(paseoB, codexA, f.root))
	for _, verb := range []string{"verify", "apply"} {
		r, err = PaseoJointFront(verb, p, func() error { t.Fatal("native callback replayed"); return nil })
		if err == nil || r["goal_status"] != "unknown" || r["modified"] != true || r["mutation_started"] != true {
			t.Fatal(verb, r, err)
		}
	}
}

func paseoTestNative(p doc, id string) string {
	w := obj(p["frontend"])
	if paseoJointEngine(w) != "codex" {
		id += ".jsonl"
	}
	return filepath.Join(text(w["native"]), id)
}

// A child process can die with the legacy journal locked on either side of
// the TxF commit. Use the actual transaction and event writer in both cases.
func TestPaseoJointCrash(t *testing.T) {
	if point := os.Getenv("RATEL_TEST_PASEO_STOP"); point != "" {
		path, err := legacy.PlanLocation("joint-paseo-test", "")
		if err != nil {
			t.Fatal(err)
		}
		p, err := legacy.ReadPlan(path)
		if err != nil {
			t.Fatal(err)
		}
		front, ch, err := paseoJointChild(p)
		if err != nil {
			t.Fatal(err)
		}
		_, err = jointOfflineFront("apply", front, ch, paseoJointView, func(plan doc, tx *hostfs.FileTransaction, mark legacy.Checkpoint) (legacy.BatchResult, error) {
			return paseoTransaction(plan, tx, func(id, stage string, changed bool) error {
				if stage == "mutation_observed" && point == "before" {
					os.Exit(71)
				}
				err := mark(id, stage, changed)
				if err == nil && stage == "mutation_observed" && point == "after" {
					os.Exit(72)
				}
				return err
			}, func() error { return os.Remove(paseoTestNative(p, codexA)) })
		})
		t.Fatal("missing crash point", err)
	}
	for _, engine := range []string{"codex", "claude", "pi", "antigravity"} {
		for _, point := range []string{"before", "after", "lost-reply"} {
			t.Run(engine+"/"+point, func(t *testing.T) {
				f := newPaseoFixture(t)
				if engine != "codex" {
					f.provider(t, engine)
				}
				p := f.plan(t)
				keeper := paseoTestNative(p, codexB)
				before, err := os.ReadFile(keeper)
				if err != nil {
					t.Fatal(err)
				}
				if point == "lost-reply" {
					calls := 0
					r, err := PaseoJointFront("apply", p, func() error {
						calls++
						if err := os.Remove(paseoTestNative(p, codexA)); err != nil {
							return err
						}
						return errors.New("lost native response")
					})
					if err == nil || calls != 1 || r["goal_status"] != "unknown" || r["mutation_started"] != true {
						t.Fatal("unconfirmed native result", r, err, calls)
					}
				} else {
					cmd := exec.Command(os.Args[0], "-test.run=^TestPaseoJointCrash$")
					cmd.Env = append(os.Environ(), "RATEL_TEST_PASEO_STOP="+point)
					out, err := cmd.CombinedOutput()
					if err == nil || cmd.ProcessState.ExitCode() != map[string]int{"before": 71, "after": 72}[point] {
						t.Fatalf("child: %v %s", err, out)
					}
				}
				if _, err := os.Lstat(paseoTestNative(p, codexA)); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("native action did not complete")
				}
				for _, verb := range []string{"status", "verify", "apply"} {
					r, err := PaseoJointFront(verb, p, func() error { t.Fatal("replayed interrupted operation"); return nil })
					if r["mutation_started"] != true {
						t.Fatal(verb, r, err)
					}
					if point == "after" {
						if err != nil || r["goal_status"] != "complete" || r["modified"] != true {
							t.Fatal(verb, r, err)
						}
					} else if err == nil || r["goal_status"] != "unknown" {
						t.Fatal(verb, r, err)
					}
				}
				if err := paseoJointView(doc{"proof": p["frontend"]}, point == "after"); err != nil {
					t.Fatal("unexpected registry after crash", err)
				}
				if after, err := os.ReadFile(keeper); err != nil || string(before) != string(after) {
					t.Fatal("keeper changed during recovery", err)
				}
			})
		}
	}
}

func TestPaseoJointUnconfirmed(t *testing.T) {
	f := newPaseoFixture(t)
	p := f.plan(t)
	calls := 0
	for _, verb := range []string{"apply", "status", "verify", "apply"} {
		r, e := PaseoJointFront(verb, p, func() error {
			calls++
			return errors.New("unconfirmed native dispatch")
		})
		if e == nil || r["goal_status"] != "unknown" || r["mutation_started"] != true || calls != 1 {
			t.Fatal(verb, r, e, calls)
		}
		if verb == "verify" && e.Error() != "paseo_offline_approved_frontend_still_present" {
			t.Fatal("remaining frontend was not verified", e)
		}
	}
	if e := paseoJointView(doc{"proof": p["frontend"]}, false); e != nil {
		t.Fatal("unconfirmed native dispatch changed a registration", e)
	}
}

func TestPaseoJointGuards(t *testing.T) {
	for _, kind := range []string{"shared", "conflict", "detached", "copy", "replica", "binary", "launch", "provider", "pid"} {
		t.Run(kind, func(t *testing.T) {
			f := newPaseoFixture(t)
			a := paseoTestAgent(paseoA, codexA, f.root)
			switch kind {
			case "shared":
				paseoTestWrite(t, f.b, paseoTestAgent(paseoB, strings.ToUpper(codexA), f.root))
			case "conflict":
				obj(a["runtimeInfo"])["sessionId"] = codexB
				paseoTestWrite(t, f.a, a)
			case "detached":
				delete(a, "runtimeInfo")
				delete(a, "persistence")
				paseoTestWrite(t, f.a, a)
			case "copy":
				paseoTestWrite(t, filepath.Join(f.root, "agents", "copy.json"), a)
			case "replica":
				if e := os.MkdirAll(filepath.Join(os.Getenv("APPDATA"), "Paseo", "IndexedDB", "paseo_app_0.indexeddb.leveldb"), 0700); e != nil {
					t.Fatal(e)
				}
			case "binary":
				f.o["codex_bin"] = []string{f.manifest}
			case "launch":
				a["launchEnv"] = doc{"CODEX_HOME": f.root}
				paseoTestWrite(t, f.a, a)
			case "provider":
				paseoTestWrite(t, filepath.Join(f.root, "config.json"), doc{"version": 1, "agents": doc{"providers": doc{"codex": doc{"env": doc{"CODEX_HOME": f.root}}}}})
			case "pid":
				paseoTestWrite(t, filepath.Join(f.root, "paseo.pid"), "busy")
			}
			if _, e := PaseoJointPlan(f.o); e == nil {
				t.Fatal("qualified unsupported registration")
			}
		})
	}
}

func TestPaseoJointDrift(t *testing.T) {
	for _, kind := range []string{"proof", "neighbor", "identity", "config", "new-reference", "restoration", "server", "binary", "root"} {
		t.Run(kind, func(t *testing.T) {
			f := newPaseoFixture(t)
			p := f.plan(t)
			switch kind {
			case "proof":
				obj(p["frontend"])["native_ids"] = []any{codexB}
			case "neighbor":
				paseoTestWrite(t, f.b, paseoTestAgent(paseoB, codexA, f.root))
			case "identity":
				old := filepath.Join(f.root, "original")
				if e := os.Rename(f.a, old); e != nil {
					t.Fatal(e)
				}
				data, e := os.ReadFile(old)
				if e != nil || os.WriteFile(f.a, data, 0600) != nil {
					t.Fatal("cannot prepare identical replacement")
				}
			case "config":
				paseoTestWrite(t, filepath.Join(f.root, "config.json"), doc{"version": 1})
			case "new-reference":
				const extra = "ed111111-1111-4111-8111-111111111111"
				paseoTestWrite(t, filepath.Join(f.root, "agents", extra+".json"), paseoTestAgent(extra, codexA, f.root))
			case "restoration":
				paseoTestWrite(t, filepath.Join(f.root, "paseo.db"), doc{})
			case "server":
				paseoTestWrite(t, filepath.Join(f.root, "server-id"), "changed")
			case "binary":
				paseoTestWrite(t, filepath.Join(filepath.Dir(f.root), "runtime.exe"), "changed")
			case "root":
				if err := os.Rename(f.native, f.native+".held"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(f.native, 0700); err != nil {
					t.Fatal(err)
				}
			}
			r, e := PaseoJointFront("apply", p, func() error { t.Fatal("unexpected native dispatch"); return nil })
			if e == nil || r["mutation_started"] != false || r["modified"] != false {
				t.Fatal(kind, r, e)
			}
		})
	}
}
