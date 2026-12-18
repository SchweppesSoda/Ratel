package native

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCindyIndependentDesktopRouting(t *testing.T) {
	root := isolatedOperationHome(t)
	profile := os.Getenv("USERPROFILE")
	home := filepath.Join(profile, ".codex")
	put(t, filepath.Join(home, "state_5.sqlite"), doc{})
	if routingConflict(root, "", "", profile, profile, true) == "" {
		t.Fatal("no Desktop state")
	}
	put(t, filepath.Join(home, ".codex-global-state.json"), doc{})
	if routingConflict(root, "", "", "", profile, true) != "" ||
		routingConflict(root, "", "", profile, profile, false) == "" ||
		routingConflict(root, "", "", root, profile, true) == "" ||
		routingConflict(root, "", root, profile, profile, true) == "" ||
		routingConflict(root, root, "", profile, profile, true) == "" {
		t.Fatal("unproven or overlapping routing")
	}
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("sqlite_home = 'somewhere'"), 0600); err != nil {
		t.Fatal(err)
	}
	if routingConflict(root, "", "", profile, profile, true) == "" {
		t.Fatal("configuration override")
	}
}

func TestConsumerBoundaries(t *testing.T) {
	root, _, id := jointNativeSample(t)
	files := independentProfiles(t)
	mixedProfiles(t, files, []string{id})
	home := os.Getenv("USERPROFILE")
	review := func() (doc, error) { _, proof, e := desktopProtection(nil, home, root, nil, id); return proof, e }
	before, e := review()
	if e != nil {
		t.Fatal(e)
	}
	cindy := filepath.Dir(files[2])
	for _, p := range []string{filepath.Join(cindy, "new-updater.log"), filepath.Join(home, ".t3", "userdata", "new-preferences"), filepath.Join(home, ".paseo", "new.log"), filepath.Join(os.Getenv("APPDATA"), "Paseo", "new-cache", "data")} {
		put(t, p, doc{"display": id})
	}
	after, e := review()
	if e != nil || !same(before, after) {
		t.Fatal("unrelated change invalidated approval", e)
	}
	private := filepath.Join(cindy, "codex-home")
	if !independentRuntime(root, private, "") || independentRuntime(root, root, "") || independentRuntime(root, private, root) || independentRuntime(root, "", "") {
		t.Fatal("runtime routing")
	}
	dir := filepath.Join(cindy, "codex-accounts", sha([]byte("one")), "thread-index", "locations")
	path := filepath.Join(dir, id+".json")
	put(t, path, doc{"threadId": id, "path": filepath.Join(private, "sessions", "rollout-2026-12-11T00-00-00-"+id+".jsonl"), "sqliteHome": root})
	if _, e = review(); e == nil {
		t.Fatal("shared repair path admitted")
	}
	if _, _, e = desktopProtection(nil, home, root, nil, "11111111-2222-4444-8888-000000000001"); e != nil {
		t.Fatal("other ID inherited risk", e)
	}
}
