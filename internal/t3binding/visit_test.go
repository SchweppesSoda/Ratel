package t3binding

import (
	"database/sql"
	"testing"
)

func TestRecordedThreadVisit(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("CREATE TABLE orchestration_events(aggregate_kind, event_type, payload_json)"); err != nil {
		t.Fatal(err)
	}

	// Nightly 5967 appends a compact event when an imported thread is opened.
	const visit = `{"lastVisitedAt":"2026-12-10T07:35:27.145Z","opens":{"openedAt":1796908599801,"score":1,"picks":[]}}`
	if _, err := tx.Exec("INSERT INTO orchestration_events VALUES ('thread', 'thread.visit-recorded', ?)", visit); err != nil {
		t.Fatal(err)
	}
	r := reader{ctx: t.Context(), tx: tx}
	if err := qualifyEvents(r); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"$.unknownField", "$.opens.restoreCursor"} {
		if _, err := tx.Exec("UPDATE orchestration_events SET payload_json=json_set(?, ?, 'unexpected')", visit, path); err != nil {
			t.Fatal(err)
		}
		if err := qualifyEvents(r); err != unverified {
			t.Fatalf("unexpected qualification for %s: %v", path, err)
		}
	}
}
