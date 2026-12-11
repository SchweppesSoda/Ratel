package native

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func TestAggregateRolloutMembership(t *testing.T) {
	root := isolatedOperationHome(t)
	sessions := filepath.Join(root, "sessions")
	day := filepath.Join(sessions, "2026")
	if err := os.MkdirAll(filepath.Join(day, "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	neighbor := filepath.Join(day, "retained.txt")
	index := filepath.Join(root, aggregateName)
	const residual = "8b002a50-202d-474c-a0b3-2749915224a9"
	for path, body := range map[string]string{neighbor: "untouched", index: "{\"id\":\"" + residual + "\"}\r\n"} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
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
	freeze := func() *aggregateSnapshot {
		t.Helper()
		s, err := freezeAggregate(root)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	initial := freeze()
	export := filepath.Join(t.TempDir(), "approved.json")
	result, rc, ok := aggregatePlan(preparedSnapshot(root), options{"platform": {"native"}, "codex_home": {root}, "out": {export}})
	if rc != 0 || !ok {
		t.Fatal(result)
	}
	plan, err := legacy.ReadPlan(export)
	if err != nil {
		t.Fatal(err)
	}
	action, ok := aggActions(plan)
	metadata := initial.directoryMetadata()
	if !ok || len(metadata) != 2 || canonical(result.(doc)["approved_directory_metadata"]) != canonical(metadata) || aggregateBefore(initial, plan, action) != nil {
		t.Fatal("missing explicit approval for native home and sessions", result)
	}
	for _, field := range []string{"approved_directory_metadata", "native_legacy_repair"} {
		old := shallow(plan)
		delete(old, field)
		if aggregateBefore(initial, old, action) == nil {
			t.Fatal("accepted approval without", field)
		}
	}
	for _, commit := range []bool{false, true} {
		tx, err := hostfs.StartFileTransaction()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Close()
		attempts := 0
		modified, err := initial.fenceRollouts(tx, func() error {
			attempts++
			return nil
		})
		if err != nil || !modified || attempts != 1 {
			t.Fatal(modified, attempts, err)
		}
		for _, path := range []string{neighbor, filepath.Join(day, residual+".jsonl"), filepath.Join(root, "state_5.sqlite-wal")} {
			if os.WriteFile(path, []byte("unapproved"), 0600) == nil {
				t.Fatal("concurrent write", path)
			}
		}
		if os.Mkdir(filepath.Join(root, "archived_sessions"), 0700) == nil ||
			os.Rename(day, filepath.Join(root, "other")) == nil ||
			os.Link(neighbor, filepath.Join(root, "alias")) == nil {
			t.Fatal("membership changed during publication")
		}
		if commit {
			if err = tx.Commit(); err != nil {
				t.Fatal(err)
			}
		}
		tx.Close()
		if err := aggregateBefore(freeze(), plan, action); err != nil {
			t.Fatal("transaction changed an unselected member", err)
		}
	}
	if err = os.Rename(sessions, filepath.Join(root, "original")); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(sessions, 0700); err != nil {
		t.Fatal(err)
	}
	replaced := freeze()
	if replaced.fingerprint != initial.fingerprint || aggregateBefore(replaced, plan, action) == nil {
		t.Fatal("old v1 line evidence masked a directory replacement")
	}
	tx, err := hostfs.StartFileTransaction()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	if _, err = initial.fenceRollouts(tx, func() error { t.Fatal("attempt on replacement"); return nil }); err == nil {
		t.Fatal("replaced directory acquired original authority")
	}
}
