package frontrecords

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestWorkBuddyRelationObservationBindsRequestAndOwner(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const session = "00000000-0000-4000-8000-000000000001"
	const owner = "00000000-0000-4000-8000-000000000002"
	const otherOwner = "00000000-0000-4000-8000-000000000003"
	_, err = db.Exec(`CREATE TABLE session_turn_interruptions(session_id, request_id);
		CREATE TABLE session_model_switch_events(session_id, id, user_id, anchor_request_id)`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO session_turn_interruptions VALUES(?, 'first')", session); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO session_model_switch_events VALUES(?, 'event', ?, 'anchor')", session, owner); err != nil {
		t.Fatal(err)
	}
	observe := func() (string, bool) {
		t.Helper()
		s := buddyData{layout: buddyLayout{display: "current", modelSwitches: true}, sessions: map[string]*buddyRecord{}}
		r := s.record(session)
		r.row = doc{"user_id": owner}
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err := s.currentRelations(context.Background(), tx); err != nil {
			t.Fatal(err)
		}
		if r.modelSwitches != 1 || r.interruptions != 1 {
			t.Fatal("unexpected relation counts")
		}
		return string(r.relations.Sum(nil)), r.codes["workbuddy_model_switch_owner_unverified"]
	}
	first, conflict := observe()
	if conflict {
		t.Fatal("original rows belong to one owner")
	}
	if _, err := db.Exec("UPDATE session_turn_interruptions SET request_id = 'other'"); err != nil {
		t.Fatal(err)
	}
	requestChanged, conflict := observe()
	if conflict || requestChanged == first {
		t.Fatal("replacement interruption was accepted with the original keys")
	}
	if _, err := db.Exec("UPDATE session_model_switch_events SET user_id = ?", otherOwner); err != nil {
		t.Fatal(err)
	}
	if current, conflict := observe(); !conflict || current == requestChanged {
		t.Fatal("same-count owner substitution was not distinguished")
	}
}

func TestWorkBuddyStartupMarkersAreLocalEvidence(t *testing.T) {
	root := t.TempDir()
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(t.TempDir(), "workbuddy.db")
	write(outside, "original")
	report := func() doc {
		t.Helper()
		obs := observeBuddyStartup(root)
		if obs["coverage"] != "local_markers_only" {
			t.Fatal(obs)
		}
		return obs
	}
	write(filepath.Join(root, ".fallback-merged-other"), "unrelated")
	if report()["marker_count"] != 0 {
		t.Fatal("invalid marker name included in startup history")
	}
	path := filepath.Join(root, ".fallback-merged-1abc")
	content := "source=" + filepath.Dir(outside)
	write(path, content)
	before := report()
	if before["marker_count"] != 1 || text(before["markers_sha256"]) == "" {
		t.Fatal(before)
	}
	write(outside, "changed")
	if !sameJSON(before, report()) {
		t.Fatal("marker inspection followed a path outside the profile")
	}
	if err := os.Rename(path, filepath.Join(root, "previous")); err != nil {
		t.Fatal(err)
	}
	write(path, content)
	if sameJSON(before, report()) {
		t.Fatal("same-content replacement kept the original marker evidence")
	}
}
