package maintenance

import (
	"encoding/binary"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func write(t *testing.T, path string, b []byte) {
	t.Helper()
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(path, b, 0600); e != nil {
		t.Fatal(e)
	}
}
func TestPhysicalSpace(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "workspace")
	write(t, filepath.Join(nested, "大文件.dat"), make([]byte, 5000))
	shared := filepath.Join(root, "shared")
	write(t, shared, make([]byte, 1000))
	if e := os.Link(shared, filepath.Join(nested, "other-entry")); e != nil {
		t.Fatal(e)
	}
	link := filepath.Join(root, "redirect")
	if isWindows {
		cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"), "/d", "/c", "mklink", "/J", link, nested)
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("junction: %s %v", out, e)
		}
	} else if e := os.Symlink(nested, link); e != nil {
		t.Fatal(e)
	}
	raw := make([]byte, 8)
	binary.LittleEndian.PutUint32(raw, 0xc103cac3)
	binary.LittleEndian.PutUint32(raw[4:], 0x30000)
	write(t, filepath.Join(root, "Cache", "Cache_Data", "index"), raw)
	write(t, filepath.Join(root, "Cache", "Cache_Data", "data_0"), make([]byte, 20))
	opts := map[string][]string{}
	got := space([]profile{{"cindy", root, ""}, {"codex", nested, ""}}, []string{"caches"}, time.Now().UnixNano(), 2, opts, spaceBudget)
	sums := got["by_decision"].(map[string]*usage)
	if total := got["total"].(*usage); total.Logical != 6028 || total.Files != 4 || total.Unmeasured != 0 || sums["eligible"].Logical != 28 || sums["protected"].Logical != 1000 || got["duplicate_file_entries"] != 1 {
		t.Fatalf("physical allocation, owners or deduplication mismatch: %#v %#v %v", total, sums, got["duplicate_file_entries"])
	}
	top := got["top_unknown"].([]*fileRow)
	if len(top) != 1 || top[0].Path != filepath.Join(nested, "大文件.dat") || len(top[0].Clients) != 2 {
		t.Fatal(top)
	}
	gaps := got["scan_gaps"].([]object)
	if len(gaps) != 1 || gaps[0]["path"] != link || gaps[0]["reason"] != "redirect_not_traversed" {
		t.Fatal(gaps)
	}
	limited := space([]profile{{"cindy", root, ""}}, []string{"caches"}, time.Now().UnixNano(), 1, opts, 1)
	if limited["total"].(*usage).Files != 0 || len(limited["scan_gaps"].([]object)) == 0 {
		t.Fatal("entry budget not reported")
	}
	t.Logf("fixtures root=%s total=%+v eligible=%+v protected=%+v", root, got["total"], sums["eligible"], sums["protected"])
}
func TestSingleLinkAndExclusions(t *testing.T) {
	root := t.TempDir()
	raw := make([]byte, 8)
	binary.LittleEndian.PutUint32(raw, 0xc103cac3)
	binary.LittleEndian.PutUint32(raw[4:], 0x20001)
	for _, s := range []string{"Cache/Cache_Data/index", "Cache/Cache_Data/data_0"} {
		write(t, filepath.Join(root, filepath.FromSlash(s)), raw)
	}
	for _, ex := range []string{"Cache", "Cache/Cache_Data/data_0", "Cache/Cache_Data/not-yet-present", "unrelated"} {
		out, code := Run([]string{"maintenance", "inventory"}, map[string][]string{"client": {"cindy"}, "root": {root}, "category": {"caches"}, "exclude_path": {ex}})
		if code != 0 {
			t.Fatal(out)
		}
		profile := out.(object)["profiles"].([]object)[0]
		rows := profile["observations"].([]object)
		reason := "explicitly_excluded_from_cleanup"
		if ex == "unrelated" {
			reason = "qualified_chromium_blockfile_cache"
		}
		if len(rows) != 1 || rows[0]["reason"] != reason {
			t.Fatalf("%s: %#v", ex, rows)
		}
	}
	badRoot, code := Run([]string{"maintenance", "inventory"}, map[string][]string{"client": {"cindy"}, "root": {filepath.Join(root, "missing")}})
	if code != 0 || badRoot.(object)["profiles"].([]object)[0]["reason"] != "FileNotFoundError" {
		t.Fatal(badRoot)
	}
}
func TestRuntimeInventoryFreezesMetadata(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "packages", "standalone", "releases", "1.2.3-x86_64-pc-windows-msvc", "bin", "codex.exe")
	write(t, p, []byte("fixture binary"))
	out, code := Run([]string{"maintenance", "inventory"}, map[string][]string{"client": {"codex"}, "root": {root}, "category": {"runtimes"}})
	if code != 0 {
		t.Fatal(out)
	}
	profile := out.(object)["profiles"].([]object)[0]
	r := profile["runtime_inventory"].(object)
	rows := r["candidates"].([]object)
	if len(rows) != 1 || len(rows[0]["snapshot_sha256"].(string)) != 64 || rows[0]["logical_bytes"].(int64) != 14 {
		t.Fatal(r)
	}
	b, e := json.Marshal(r)
	if e != nil {
		t.Fatal(e)
	}
	if len(b) == 0 {
		t.Fatal("empty report")
	}
}
