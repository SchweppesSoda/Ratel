package environment

import (
	"encoding/json"
	"errors"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPiInstallIdentityAndRelease(t *testing.T) {
	home := t.TempDir()
	path := ""
	for _, suffix := range []string{"1", "2"} {
		dir := filepath.Join(home, "CindyGlobal", "pi", "1.2.3-beta.4-00000000-0000-4000-8000-00000000000"+suffix)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "pi.exe"), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	data := Collect(Options{Home: home, AppData: home, Env: map[string]string{}, PathValue: &path, Clients: []string{"cindy"}})
	r := data["runtimes"].([]Row)
	if len(r) != 2 || r[0]["id"] == r[1]["id"] || r[0]["version"] != "1.2.3-beta.4" || r[1]["version"] != "1.2.3-beta.4" || r[0]["selection"] != "unknown" {
		t.Fatal("install identifier polluted version or merged separate installations")
	}
}

func TestCandidatesAndFailureCoverage(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "用户")
	paths := []string{filepath.Join(home, "one"), filepath.Join(home, "two")}
	for _, dir := range paths {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "codex.exe"), []byte("NEVER EXECUTE"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	path := strings.Join(paths, string(os.PathListSeparator))
	proc := filepath.Join(paths[1], "codex.exe")
	o := Options{Home: home, PathValue: &path, Env: map[string]string{}, Clients: []string{"codex"}, Processes: []string{proc}}
	r := Collect(o)
	rs := r["runtimes"].([]Row)
	if len(rs) != 2 || rs[0]["selection"] != "unknown" || rs[1]["selection"] != "observed_process_path" || Doctor(r) != "attention" {
		t.Fatalf("runtime evidence: %v", rs)
	}
	p := hostfs.NewProbe()
	p.Lstat = func(f string) (os.FileInfo, error) {
		if f == paths[0] {
			return nil, os.ErrPermission
		}
		if strings.HasPrefix(f, paths[0]+string(filepath.Separator)) {
			t.Fatalf("descended through inaccessible %s", f)
		}
		return os.Lstat(f)
	}
	o.Probe = p
	r = Collect(o)
	if len(r["runtimes"].([]Row)) != 1 || len(p.Issues) != 1 || p.Issues[0].Code != "unreadable" || Doctor(r) != "inconclusive" {
		t.Fatal(r)
	}
}
func TestConfigProjectionRejectsDuplicatesAndSkipsBodies(t *testing.T) {
	home, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	root := filepath.Join(home, ".paseo")
	if e = os.Mkdir(root, 0700); e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(root, "config.json")
	o := Options{Home: home, Env: map[string]string{}, Clients: []string{"paseo"}}
	for _, test := range []struct{ data, status string }{{`{"version":1,"agents":{"providers":{"pi":{"command":["pi","HIDDEN_ARG"],"env":{"SECRET":"PRIVATE"}}}}}`, "bounded"}, {`{"version":1,"version":1,"agents":{"providers":{}}}`, "partial"}} {
		if e = os.WriteFile(file, []byte(test.data), 0600); e != nil {
			t.Fatal(e)
		}
		r := Collect(o)
		raw, e := json.Marshal(r)
		if e != nil || strings.Contains(string(raw), "PRIVATE") || strings.Contains(string(raw), "HIDDEN_ARG") || r["coverage"].(Row)["status"] != test.status {
			t.Fatal("metadata projection", e, string(raw))
		}
	}
	_, e = os.Stat(filepath.Join(root, "profiles"))
	if !errors.Is(e, os.ErrNotExist) {
		t.Fatal("modified profile")
	}
}
