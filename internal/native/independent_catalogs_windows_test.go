package native

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

func projectCatalogs(t *testing.T, dir, title string) []string {
	t.Helper()
	migration, err := os.ReadFile("../cindyrecords/testdata/0177_review_start_receipts.sql")
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, name := range []string{"cindy-one.db", "cindy-one.db.bak.1", "cindy-one.db.bak.2", "cindy-one.db.bak.3"} {
		path := filepath.Join(dir, name)
		expandSchema(t, "../cindyrecords/testdata/cindy_0176_empty.db.gz", path)
		db := probeDB(t, path, strings.ReplaceAll(string(migration), "\r\n", "\n"))
		execProbeSQL(t, db, "INSERT INTO project_aliases(project_key,alias,updated_at) VALUES(?,?,1)", "local:"+dir, title)
		execProbeSQL(t, db, "INSERT INTO recent_workdirs(path,last_used_at) VALUES(?,1)", dir)
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		files = append(files, path)
	}
	return files
}

func TestIndependentProjectCatalogs(t *testing.T) {
	root, exe, id := jointNativeSample(t)
	base := independentProfiles(t)
	files := projectCatalogs(t, filepath.Dir(base[2]), id)
	front := frontendApproval{"native", filepath.Join(root, "sqlite"), "fixture", nil}
	z, err := approveBoundManual(preparedSnapshot(root), options{"codex_home": {root}, "codex_bin": {exe}, "thread_id": {id}}, front)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := hostfs.DecodeJSON([]byte(canonical(z.proof.wire())))
	if err != nil {
		t.Fatal(err)
	}
	proof, err := frozenProof(raw.(doc))
	if err != nil {
		t.Fatal(err)
	}
	proof.frontend = front
	release, _, err := guardJointTransaction(&proof, nil)
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer release()
		for _, file := range files {
			for _, suffix := range []string{"", "-wal", "-shm", "-journal", ".bak.4"} {
				if os.WriteFile(file+suffix, nil, 0600) == nil {
					t.Fatal("missing lease", suffix)
				}
			}
		}
		if err := proof.validateSource(nil); err != nil {
			t.Fatal(err)
		}
	}()
	reject := func() {
		t.Helper()
		if _, _, err := desktopProtection(nil, os.Getenv("USERPROFILE"), os.Getenv("CODEX_HOME"), nil); err == nil || proof.validateSource(nil) == nil {
			t.Fatal("accepted recovery data")
		}
	}
	for i, file := range files {
		original, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		db := probeDB(t, file, "")
		switch i {
		case 0:
			execProbeSQL(t, db, "INSERT INTO sessions(id,sdk_session_id,agent_kind,working_dir,created_at,updated_at) VALUES('s',?,'codex','same',1,1)", id)
		case 1:
			execProbeSQL(t, db, "INSERT INTO sessions(id,sdk_session_id,agent_kind,agent_device_id,working_dir,created_at,updated_at) VALUES('s',?,'codex','unknown','same',1,1)", otherThread)
		case 2:
			execProbeSQL(t, db, "CREATE TABLE import_archive(id TEXT)")
		case 3:
			execProbeSQL(t, db, "INSERT INTO sessions(id,agent_kind,working_dir,created_at,updated_at) VALUES('s','claude','same',1,1)")
			execProbeSQL(t, db, "INSERT INTO messages(id,client_id,session_id,role,content,created_at) VALUES('m','c','s','agent_switch',?,1)", canonical(doc{"fromSdkSessionId": id}))
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		reject()
		if err := os.WriteFile(file, original, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := proof.validateSource(nil); err != nil {
		t.Fatal(err)
	}
	db := probeDB(t, files[3], "UPDATE project_aliases SET alias='other'")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if proof.validateSource(nil) == nil {
		t.Fatal("changed display metadata inherited approval")
	}
	if _, _, err := desktopProtection(nil, os.Getenv("USERPROFILE"), os.Getenv("CODEX_HOME"), nil); err != nil {
		t.Fatal("fresh qualification", err)
	}
	put(t, filepath.Join(filepath.Dir(files[0]), "codex-accounts", sha([]byte("one")), "thread-index", "locations", id+".json"), doc{"threadId": id, "path": filepath.Join(root, "sessions", "absent.jsonl")})
	reject()
	if ids := preparedSnapshot(root).ids(); len(ids) != 1 || ids[0] != id {
		t.Fatal("changed native records")
	}
}
