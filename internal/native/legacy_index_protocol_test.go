package native

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func TestAggregateApprovalBindsMixedLinesAndOriginalObject(t *testing.T) {
	root := isolatedOperationHome(t)
	db, err := sql.Open("sqlite", filepath.Join(root, "state_5.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("CREATE TABLE threads(id TEXT PRIMARY KEY, rollout_path TEXT,source TEXT,archived INTEGER,cwd TEXT); CREATE TABLE thread_spawn_edges(parent_thread_id TEXT,child_thread_id TEXT)"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	const prefix = "\xef\xbb\xbf{\"unmapped\":\"保留\"} \r\n"
	const suffix = "malformed-neighbor\n{\"unmapped\":\"no-final-LF\"}"
	const id = "8b002a50-202d-474c-a0b3-2749915224a9"
	const row = "{\"id\":\"" + id + "\",\"thread_name\":\"duplicate\"}"
	original := []byte(prefix + row + "\n" + row + "\r\n" + suffix)
	index := filepath.Join(root, aggregateName)
	if err = os.WriteFile(index, original, 0600); err != nil {
		t.Fatal(err)
	}
	before, err := freezeAggregate(root)
	if err != nil {
		t.Fatal(err)
	}
	if !before.hasObservedResidual || len(before.residual) != 1 || before.residual[0] != id || len(before.removed) != 2 || !bytes.Equal(before.desired, []byte(prefix+suffix)) || before.databaseSHA == "" || before.frontendRootsSHA == "" {
		t.Fatal("mixed-line selection or native witnesses differ", before.removed, before.residual)
	}
	if before.removed[0]["sha256"] != sha([]byte(row+"\n")) || before.removed[1]["sha256"] != sha([]byte(row+"\r\n")) {
		t.Fatal("approval lost the exact original line bytes", before.removed)
	}
	planPath := filepath.Join(t.TempDir(), "approved.json")
	result, rc, ok := aggregatePlan(preparedSnapshot(root), options{"platform": {"native"}, "codex_home": {root}, "out": {planPath}})
	if rc != 0 || !ok {
		t.Fatal(rc, result)
	}
	plan, err := legacy.ReadPlan(planPath)
	if err != nil {
		t.Fatal(err)
	}
	action, ok := aggActions(plan)
	if !ok || aggregateBefore(before, plan, action) != nil {
		t.Fatal("original approval did not bind its action", action)
	}
	malformed := shallow(plan)
	malformed["native_legacy_repair"] = []any{"invalid witness"}
	if aggregateBefore(before, malformed, action) == nil {
		t.Fatal("invalid proof treated as an absent historical extension")
	}
	if err = os.Rename(index, index+".original"); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(index, original, 0600); err != nil {
		t.Fatal(err)
	}
	replaced, err := freezeAggregate(root)
	if err != nil {
		t.Fatal(err)
	}
	if replaced.originalSHA != before.originalSHA || canonical(aggregateObject(replaced.identity)) == canonical(aggregateObject(before.identity)) || aggregateBefore(replaced, plan, action) == nil {
		t.Fatal("same bytes on a replacement file retained the old approval")
	}
	if err = os.Mkdir(filepath.Join(root, "sessions"), 0700); err != nil {
		t.Fatal(err)
	}
	if aggregateWritable(root, nil) == nil {
		t.Fatal("mutable rollout tree qualified for aggregate repair")
	}
}
