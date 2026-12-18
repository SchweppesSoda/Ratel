//go:build integration

package chromium

import (
	"crypto/sha256"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"testing"
)

// Golden projections from c49ac73194ff257a3a22b299c7a2eca87e51e0af,
// office_leveldb.freeze and paseo_indexeddb.freeze. Each case uses its
// own product runtime and performs writes only on disposable copies.
func runtimePath(t *testing.T, name string) string {
	t.Helper()
	value := os.Getenv(name)
	if !filepath.IsAbs(value) {
		t.Fatalf("set %s to an absolute path", name)
	}
	return value
}

func fixtureHashes(t *testing.T, root string) map[string][32]byte {
	t.Helper()
	result := map[string][32]byte{}
	err := filepath.WalkDir(root, func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		result[name] = sha256.Sum256(b)
		return nil
	})
	if err != nil || len(result) == 0 {
		t.Fatalf("fixture: %d files, %v", len(result), err)
	}
	return result
}

func checkRehearsal(t *testing.T, source, collision string, want Receipt, run func() (Receipt, error)) {
	t.Helper()
	before := fixtureHashes(t, source)
	got, err := run()
	if err != nil || got != want || !maps.Equal(before, fixtureHashes(t, source)) {
		t.Fatalf("receipt %+v, error %v, expected %+v with intact source", got, err, want)
	}
	t.Logf("cold reopen: %+v", got)
	if err := os.WriteFile(filepath.Join(source, collision), []byte("unselected collision"), 0600); err != nil {
		t.Fatal(err)
	}
	altered := fixtureHashes(t, source)
	got, err = run()
	if err == nil || got != (Receipt{}) || !maps.Equal(altered, fixtureHashes(t, source)) {
		t.Fatalf("unsafe collision result %+v: %v", got, err)
	}
}

func TestOfficeLevelDBPrivateCopy(t *testing.T) {
	c := Endpoints{Node: runtimePath(t, "LARJ_NODE"), LevelRuntime: runtimePath(t, "LARJ_LEVELDB_RUNTIME"), Temporary: t.TempDir()}
	dir := t.TempDir()
	source := filepath.Join(dir, "leveldb")
	seed, err := filepath.Abs("testdata/office_seed.cjs")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := launch(dir, c.Node, []string{seed, source}, nil, c.LevelRuntime); err != nil {
		t.Fatal(err)
	}
	want := Receipt{BeforeSHA256: "04fa11ed47b128fa036c92090a9a94818747ec26a23368a1f251c1840fc44ab3", ExpectedAfterSHA256: "e811113157073ded4da84f2224c5b1e26f714f14fe936f5a8eca6075054d5d51", Selected: 1, Records: 5, PrivateCopyVerified: true}
	checkRehearsal(t, source, "unrecognized-store-file", want, func() (Receipt, error) {
		return OfficeDrafts(c, source, []string{"chat-1"}, nil, true)
	})
}

func TestPaseoElectronPrivateCopy(t *testing.T) {
	c := Endpoints{Node: runtimePath(t, "LARJ_NODE"), ElectronRuntime: runtimePath(t, "LARJ_PASEO_ELECTRON_RUNTIME"), Temporary: t.TempDir()}
	dir := filepath.Join(t.TempDir(), "larj-paseo-fixture-proof")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	seed, err := filepath.Abs("testdata/paseo_native_seed.cjs")
	if err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "seed.json")
	if err := writeJSON(cfg, map[string]string{"mode": "seed", "schema_version": "larj.paseo-native-fixture.v1", "fixtureRoot": dir, "variant": "normal"}); err != nil {
		t.Fatal(err)
	}
	// Validate and stage the pinned runtime before its first invocation.
	private := filepath.Join(t.TempDir(), "electron")
	if err := stageElectron(c.ElectronRuntime, private); err != nil {
		t.Fatal(err)
	}
	if _, err := launch(dir, filepath.Join(private, "electron.exe"), []string{seed, cfg}, nil, ""); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(dir, "session")
	want := Receipt{BeforeSHA256: "a0af187852f9e75af614ef183ff2846e8b5455a03840754b409ca0c3163cb50e", ExpectedAfterSHA256: "78c3376d82f212b95c59ed3aa340909619f89756f8a38fb1bb9cc4e37aadc537", Selected: 2, Records: 9, PrivateCopyVerified: true}
	checkRehearsal(t, source, "IndexedDB/paseo_app_0.indexeddb.blob", want, func() (Receipt, error) {
		return PaseoIndexedDB(c, source, "srv_local", []string{"selected"}, true)
	})
}
