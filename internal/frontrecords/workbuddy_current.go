package frontrecords

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

type buddyLayout struct {
	display       string
	columns       string
	foreignKeys   string
	modelSwitches bool
}

// These are the full SQLite layouts produced by the packaged Drizzle migrator
// on a new database and on the frozen 5.6.2 fixture. A version string is never
// sufficient to identify a database, or to authorize a write.
var buddyCurrentLayouts = map[string]buddyLayout{
	"5b68de516f506b3ada8639a90f8c601c756afb814aaa2097e784290c3efe7013": {"WorkBuddy 5.12.3", "e3c44fd8689b1556ae352f93cc062886daf6cc6d682d060ed8520ba46b7bc0f9", "570768c5a837fe157b5c10f25e57fd5311b6198908a2d85db8c72246a06c7348", true},
	"c5373182d6e7e001d641d8ac5e1f58140f3ffa53dfa2de38624f5a07e1c5344d": {"WorkBuddy 5.12.3", "0144dcaa123f634674aa98e80b1da6379dd18a885ad8a05bc557fde07fac79b4", "570768c5a837fe157b5c10f25e57fd5311b6198908a2d85db8c72246a06c7348", true},
	"9c68c8d2a48668e4a0580eb418c0617a26936841d079387af9ed24f9982f2bbb": {"WorkBuddy 5.11.8", "a663405e5b4afb915df7580327955663c0cee7efb0d849e7b00c4eb8304ecb1f", "2ab3083807000f13e2d7637b55ca2a4985ae0fd8dfc4bad4b3c6351b37009eb2", false},
	"ccb4430f832cf3b9d900b471da54b029ad2959304fdb5eac1655530d28ccdfec": {"WorkBuddy 5.11.8", "e36812a008886065f36fffd074fa17c6fb61f13893008909932a71ae459714fc", "2ab3083807000f13e2d7637b55ca2a4985ae0fd8dfc4bad4b3c6351b37009eb2", false},
}

func (s *buddyData) readCurrentSchema(ctx context.Context, tx *sql.Tx, ddl string, objects [][]any) error {
	layout, ok := buddyCurrentLayouts[ddl]
	if !ok {
		return errors.New("workbuddy_schema_unknown")
	}
	columns := map[string][][]any{}
	foreign := map[string][][]any{}
	for _, object := range objects {
		if object[0] != "table" {
			continue
		}
		table := text(object[1])
		columns[table] = [][]any{}
		foreign[table] = [][]any{}
		err := query(ctx, tx, "SELECT * FROM pragma_table_info(?) ORDER BY cid", func(m doc) error {
			columns[table] = append(columns[table], []any{m["cid"], m["name"], m["type"], m["notnull"], m["dflt_value"], m["pk"]})
			return nil
		}, table)
		if err != nil {
			return err
		}
		err = query(ctx, tx, "SELECT * FROM pragma_foreign_key_list(?) ORDER BY id,seq", func(m doc) error {
			foreign[table] = append(foreign[table], []any{m["id"], m["seq"], m["table"], m["from"], m["to"], m["on_update"], m["on_delete"], m["match"]})
			return nil
		}, table)
		if err != nil {
			return err
		}
	}
	if buddyHash(columns) != layout.columns || buddyHash(foreign) != layout.foreignKeys {
		return errors.New("workbuddy_schema_unknown")
	}
	s.layout = layout
	return nil
}

func (s *buddyData) currentRelations(ctx context.Context, tx *sql.Tx) error {
	if s.layout.display == "" {
		return nil
	}
	// A different request or event can replace the original at the same
	// count. Project only keys and owners, never presentations or model names.
	q := "SELECT session_id, 0, request_id, '', '' FROM session_turn_interruptions"
	if s.layout.modelSwitches {
		q += " UNION ALL SELECT session_id, 1, id, user_id, anchor_request_id FROM session_model_switch_events"
	}
	rows, err := tx.QueryContext(ctx, q+" ORDER BY 1,2,3")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, key, owner, anchor any
		var kind int
		if err := rows.Scan(&id, &kind, &key, &owner, &anchor); err != nil {
			return err
		}
		if !buddyUUID.MatchString(text(id)) || !buddyText(key) || !buddyText(anchor) || !utf8.ValidString(text(key)) || !utf8.ValidString(text(anchor)) {
			return errors.New("workbuddy_relation_metadata_unknown")
		}
		record := s.record(text(id))
		if kind == 0 {
			record.interruptions++
		} else {
			if !buddyUUID.MatchString(text(owner)) {
				return errors.New("workbuddy_model_switch_metadata_unknown")
			}
			record.modelSwitches++
			if owner != record.row["user_id"] {
				record.codes["workbuddy_model_switch_owner_unverified"] = true
			}
		}
		if record.interruptions > 20000 || record.modelSwitches > 20000 || len(s.sessions) > 20000 {
			return errors.New("workbuddy_discovery_limit_exceeded")
		}
		if record.relations == nil {
			record.relations = sha256.New()
		}
		record.relations.Write(python([]any{kind, key, owner, anchor}, true))
	}
	return rows.Err()
}

func (s *buddyData) spaceHistories() error {
	if s.layout.display == "" {
		return nil
	}
	dir := filepath.Join(s.root, "space-history", "conversations")
	entries, err := s.files.children(dir, true)
	if err != nil {
		return err
	}
	for _, path := range entries {
		id, ok := strings.CutSuffix(filepath.Base(path), ".json")
		if !ok || !buddyUUID.MatchString(id) {
			return errors.New("workbuddy_space_history_identity_unverified")
		}
		raw, err := s.files.raw(path)
		if err != nil {
			return err
		}
		obj, err := hostfs.DecodeJSON(raw)
		if err != nil {
			return errors.New("workbuddy_space_history_identity_unverified")
		}
		v, ok := obj.(doc)
		if !ok || len(v) != 3 || v["sessionId"] != id || v["version"] != json.Number("1") {
			return errors.New("workbuddy_space_history_identity_unverified")
		}
		entries, ok := v["spaceIdHistory"].([]any)
		if !ok || len(entries) > 20000 {
			return errors.New("workbuddy_space_history_identity_unverified")
		}
		identity, ok := fileIdentity(path, "file")
		if !ok {
			return errors.New("workbuddy_space_history_identity_unverified")
		}
		r := s.record(id)
		r.spaceHistory = doc{"path": path, "entry_count": len(entries)}
		r.spaceHistorySHA = buddyHash([]any{identity, sha(raw)})
	}
	return nil
}

func (s *buddyData) currentMetadata(r *buddyRecord, t *target) {
	if s.layout.display == "" {
		return
	}
	t.metadata["coverage"].(doc)["supported_schema"] = s.layout.display
	t.metadata["coverage"].(doc)["space_history"] = "matched_filename_and_session_id"
	t.metadata["coverage"].(doc)["mutation_scope"] = "unqualified"
	t.metadata["turn_interruption_count"] = r.interruptions
	if r.relations != nil {
		t.metadata["relation_keys_sha256"] = hex.EncodeToString(r.relations.Sum(nil))
	}
	if s.layout.modelSwitches {
		t.metadata["model_switch_event_count"] = r.modelSwitches
	}
	if r.spaceHistory != nil {
		t.metadata["space_history"] = r.spaceHistory
		t.metadata["space_history_evidence_sha256"] = r.spaceHistorySHA
	}
}
