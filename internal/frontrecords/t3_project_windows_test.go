package frontrecords

import (
	"compress/gzip"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestT3CompactedProject(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "missing")
	source := filepath.Join(dir, "statev2.sqlite")
	file, e := os.Open("../t3schema/testdata/projects.db.gz")
	if e != nil {
		t.Fatal(e)
	}
	defer file.Close()
	gz, e := gzip.NewReader(file)
	if e != nil {
		t.Fatal(e)
	}
	defer gz.Close()
	raw, e := io.ReadAll(gz)
	if e != nil || os.WriteFile(source, raw, 0600) != nil {
		t.Fatal(e)
	}
	db, e := sql.Open("sqlite", source)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	exec := func(q string, args ...any) {
		if _, e := db.Exec(q, args...); e != nil {
			t.Fatal(e)
		}
	}
	// Upgraded 120-migration databases retain the earlier search triggers.
	exec(`ALTER TABLE effect_sql_migrations RENAME TO migrations;
 CREATE TABLE "effect_sql_migrations" (
  migration_id integer PRIMARY KEY NOT NULL,
  created_at datetime NOT NULL DEFAULT current_timestamp,
  name VARCHAR(255) NOT NULL
);
 INSERT INTO effect_sql_migrations SELECT * FROM migrations;
 DROP TABLE migrations;`)
	for _, name := range []string{"orchestration_v2_message_search_insert", "orchestration_v2_message_search_update", "orchestration_v2_projection_messages_deferred_command_idx"} {
		var ddl, kind string
		if e = db.QueryRow("SELECT sql,type FROM sqlite_master WHERE name=?", name).Scan(&ddl, &kind); e != nil {
			t.Fatal(e)
		}
		exec("DROP " + kind + " " + name)
		lines := []string{}
		for _, line := range strings.Split(ddl, "\n") {
			if kind == "trigger" && strings.Contains(line, "json_valid(") {
				continue
			}
			lines = append(lines, strings.ReplaceAll(line, "AND json_valid(payload_json) ", ""))
		}
		exec(strings.Join(lines, "\n"))
	}
	id := "17e2b8f7-7744-4551-a8f7-e34a6ecb0001"
	exec("INSERT INTO projection_projects(project_id,title,workspace_root,scripts_json,created_at,updated_at) VALUES (?,'A',?,'[]','now','now'),('keep','A',?,'[]','now','now')", id, root, dir)
	exec(`INSERT INTO orchestration_events VALUES(3,'e','project',?,1,'project.meta-updated','now','update',NULL,NULL,'client',json_object('projectId',?,'workspaceRoot',?,'updatedAt','now','title','A'),'{}',2)`, id, id, root)
	exec("INSERT INTO orchestration_command_receipts VALUES('create','project',?,'now',1,'accepted',NULL,'project.create'),('update','project',?,'now',3,'accepted',NULL,'project.meta.update')", id, id)
	exec("INSERT INTO orchestration_v2_projection_metadata VALUES('event-log-pruned-through',1,4,'now')")
	plan := func(id string) error {
		_, err := prepareT3Image(source, []string{id}, doc{"binding": t3Project})
		return err
	}
	if e = plan(id); e != nil {
		t.Fatal(e)
	}
	if e = plan("keep"); e == nil {
		t.Fatal("unbound project selected")
	}
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if plan(id) == nil {
		t.Fatal("existing workspace accepted")
	}
	if e = os.Remove(root); e != nil {
		t.Fatal(e)
	}
	exec("UPDATE orchestration_command_receipts SET aggregate_id='keep' WHERE command_id='create'")
	if plan(id) == nil {
		t.Fatal("mixed ownership")
	}
}
