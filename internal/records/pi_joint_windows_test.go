package records

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

func TestPiJointParticipatingProfileOnly(t *testing.T) {
	isolate(t)
	profile := filepath.Join(os.Getenv("APPDATA"), "CindyGlobal")
	agent := filepath.Join(profile, "pi-agent-home")
	root := filepath.Join(agent, "sessions")
	path := filepath.Join(root, "project", "a.jsonl")
	put(t, path, "{\"type\":\"session\",\"version\":3,\"cwd\":\"same\",\"id\":\""+piFixtureID+"\"}\n")
	rows, err := CindyPiHandles(profile)
	if err != nil || len(rows) != 1 || rows[0]["path"] != path {
		t.Fatalf("participating profile: %v %v", rows, err)
	}
	targets := map[string]string{piFixtureID: path}
	if _, _, err := piJointScan(agent, root, "", targets, false); err == nil {
		t.Fatal("standalone plan ignored Cindy")
	}
	if _, _, err := piJointScan(agent, root, profile, targets, false); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PI_SESSION_FILE", path)
	if _, _, err := piJointScan(agent, root, profile, targets, false); err == nil {
		t.Fatal("active transcript was eligible")
	}
	t.Setenv("PI_SESSION_FILE", "")
	put(t, filepath.Join(os.Getenv("APPDATA"), "CindyDev", "other.db"), "independent")
	if _, err := CindyPiHandles(profile); err == nil {
		t.Fatal("sibling profile ignored")
	}
}

func TestPiJointExactHeaderAndRetained(t *testing.T) {
	base := isolate(t)
	agent, root := filepath.Join(base, "provider"), filepath.Join(base, "transcripts")
	if e := os.Mkdir(agent, 0700); e != nil {
		t.Fatal(e)
	}
	a, b := filepath.Join(root, "one", "a.jsonl"), filepath.Join(root, "one", "b.jsonl")
	header := func(id string) string {
		return "{\"type\":\"session\",\"version\":3,\"cwd\":\"same\",\"id\":\"" + id + "\"}\n"
	}
	put(t, a, header(piFixtureID))
	put(t, b, header(ccFixtureID))
	targets := map[string]string{piFixtureID: a}
	scan := func(after bool) doc {
		_, proof, e := piJointScan(agent, root, "", targets, after)
		if e != nil {
			t.Fatal(e)
		}
		return proof
	}
	original := scan(false)
	put(t, b, header(piFixtureID))
	if _, _, e := piJointScan(agent, root, "", targets, false); e == nil {
		t.Fatal("duplicate header accepted")
	}
	put(t, b, header(ccFixtureID))
	if hashJSON(original) == hashJSON(scan(false)) {
		t.Fatal("retained drift missed")
	}
	before := scan(false)
	if e := os.Remove(a); e != nil {
		t.Fatal(e)
	}
	if hashJSON(before) != hashJSON(scan(true)) {
		t.Fatal("retained evidence changed")
	}
	put(t, filepath.Join(root, "moved.jsonl"), header(piFixtureID))
	if _, _, e := piJointScan(agent, root, "", targets, true); e == nil {
		t.Fatal("moved residue accepted")
	}
}

func TestPiJointOriginalBatch(t *testing.T) {
	base := isolate(t)
	put(t, filepath.Join(base, "go.mod"), "module github.com/SchweppesSoda/Ratel\n")
	t.Setenv("RATEL_CHECKOUT", base)
	root, agent := filepath.Join(base, "sessions"), filepath.Join(base, "agent")
	put(t, filepath.Join(agent, "settings.json"), "{}")
	a, b := filepath.Join(root, "project", "alpha.jsonl"), filepath.Join(root, "project", "beta.jsonl")
	header := func(id string) string {
		return "{\"type\":\"session\",\"version\":3,\"cwd\":\"same\",\"id\":\"" + id + "\"}\n"
	}
	put(t, a, header(piFixtureID))
	put(t, b, header(ccFixtureID))
	bin := filepath.Join(base, "pi.exe")
	o := options{"client": {"paseo"}, "engine": {"pi"}}
	f := doc{"engine": "pi", "pi_agent_dir": agent, "native_root": root, "pi_session_dir": root, "native_ids": []string{piFixtureID}, "session_path": a, "pi_bin": bin, "objects": doc{bin: doc{"sha256": strings.Repeat("1", 64)}}}
	id := "joint-paseo-0123456789abcdef01234567"
	child, e := PiJointPlan(o, f, id, "path", "digest")
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(child)
	v, e := hostfs.DecodeJSON(raw)
	if e != nil {
		t.Fatal(e)
	}
	child = v.(doc)
	if e = PiJointValidate(child, f, o, id, "path", "digest"); e != nil {
		t.Fatal(e)
	}
	parent := doc{"native_plan": child, "plan_sha256": strings.Repeat("2", 64)}
	step := func(verb, want string) {
		t.Helper()
		r, e := PiJointStep(verb, parent, nil)
		if r["goal_status"] != want || want == "complete" && (r["modified"] != true || r["mutation_started"] != true) {
			t.Fatalf("%s %v %v", verb, r, e)
		}
	}
	step("status", "ready")
	step("apply", "complete")
	step("verify", "complete")
	close, e := PiJointHold(parent)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(a, []byte(header(piFixtureID)), 0600); e == nil {
		t.Error("target could be restored under lease")
	}
	close()
	step("apply", "complete")
	put(t, a, header(piFixtureID))
	step("verify", "unknown")
	step("apply", "unknown")
	if _, e = os.Stat(a); e != nil {
		t.Fatal("recreated session deleted")
	}
}
