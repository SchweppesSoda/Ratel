package t3binding

import (
	"database/sql"
	"errors"
	"path/filepath"
	"sort"
	"strings"
)

// The Nightly workflow store reads nested membership independently of the
// outgoing fork transfer used to identify side chats. The orchestrator follows
// the returned parents from the selected thread and its live side chats.
const liveNested = `SELECT t.thread_id,
 json_extract(t.payload_json,'$.lineage.parentThreadId') AS parent
 FROM orchestration_v2_projection_threads t
 WHERE CASE WHEN json_valid(t.payload_json) THEN json_extract(t.payload_json,'$.lineage.rootThreadId') END = (
   SELECT json_extract(member.payload_json,'$.lineage.rootThreadId') FROM orchestration_v2_projection_threads member WHERE member.thread_id=?)
 AND t.deleted_at IS NULL AND json_extract(t.payload_json,'$.lineage.parentThreadId') IS NOT NULL
 AND (json_extract(t.payload_json,'$.lineage.relationshipToParent')='subagent' OR json_extract(t.payload_json,'$.lineage.sideChat')=1)
 ORDER BY t.thread_id`

const liveForks = `SELECT DISTINCT child.thread_id FROM orchestration_v2_projection_context_transfers f
 JOIN orchestration_v2_projection_threads child ON child.thread_id=f.target_thread_id
 WHERE f.source_thread_id=? AND f.type='fork' AND child.deleted_at IS NULL
 AND json_type(child.payload_json,'$.lineage.sideChat')='true' ORDER BY child.thread_id`

const cascadeEvents = `SELECT DISTINCT thread_id FROM orchestration_v2_events
 WHERE thread_id<>? AND event_type='thread.deleted' AND
   (command_id=? OR command_id=?||':cascade:'||thread_id OR command_id=?||':side-chat:'||thread_id)
 ORDER BY thread_id`

func cascadeTables(r reader, events bool) error {
	names := []string{v2 + "threads", v2 + "context_transfers"}
	if events {
		names = append(names, "orchestration_v2_events")
	}
	for _, name := range names {
		var ddl string
		err := r.tx.QueryRowContext(r.ctx, "SELECT sql FROM sqlite_master WHERE name=? AND type='table'", name).Scan(&ddl)
		if err != nil || !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(ddl)), "CREATE TABLE") {
			return unverified
		}
	}
	return nil
}

func cascadeRow(r reader, id, command string) (object, error) {
	view := object{"record_id": id}
	var root any
	var deleted, payloadDeleted any
	err := r.tx.QueryRowContext(r.ctx, `SELECT json_extract(payload_json,'$.lineage.rootThreadId'),deleted_at,
 json_extract(payload_json,'$.deletedAt') FROM orchestration_v2_projection_threads WHERE thread_id=?`, id).Scan(&root, &deleted, &payloadDeleted)
	if errors.Is(err, sql.ErrNoRows) {
		view["selected_projection"] = "absent"
	} else if err != nil || !valid(root) || (deleted != nil && str(deleted) == "") || deleted != payloadDeleted {
		return nil, unverified
	} else {
		view["selected_projection"] = "live"
		if deleted != nil {
			view["selected_projection"] = "tombstoned"
		}
	}
	// An absent row has no current lineage. Persisted command IDs may still
	// provide positive evidence, but absence cannot certify old survivors.
	if view["selected_projection"] != "absent" {
		queue := []string{id}
		seen := map[string]bool{id: true}
		add := func(t string) {
			if !seen[t] {
				seen[t] = true
				queue = append(queue, t)
			}
		}
		if err = r.rows(liveForks, func(v object) error {
			if !valid(v["thread_id"]) {
				return unverified
			}
			add(str(v["thread_id"]))
			return nil
		}, id); err != nil {
			return nil, err
		}
		children := map[string][]string{}
		if err = r.rows(liveNested, func(v object) error {
			if !valid(v["thread_id"]) || !valid(v["parent"]) {
				return unverified
			}
			parent := str(v["parent"])
			children[parent] = append(children[parent], str(v["thread_id"]))
			return nil
		}, id); err != nil {
			return nil, err
		}
		for i := 0; i < len(queue); i++ {
			for _, child := range children[queue[i]] {
				add(child)
			}
		}
		others := append([]string{}, queue[1:]...)
		sort.Strings(others)
		view["current_cascade_thread_ids"] = others
	}
	if command != "" {
		ids := []string{}
		if err = r.rows(cascadeEvents, func(v object) error {
			if !valid(v["thread_id"]) {
				return unverified
			}
			ids = append(ids, str(v["thread_id"]))
			return nil
		}, id, command, command, command); err != nil {
			return nil, err
		}
		view["other_thread_deleted_event_ids"] = ids
	}
	return view, nil
}

func cascadeSnapshot(root string, ids []string, command string) ([]object, error) {
	root, err := ordinary(root)
	if err != nil {
		return nil, err
	}
	rows := []object{}
	err = databaseSnapshot(filepath.Join(root, "userdata", "statev2.sqlite"), func(r reader) error {
		if err := cascadeTables(r, command != ""); err != nil {
			return err
		}
		for _, id := range ids {
			row, err := cascadeRow(r, id, command)
			if err != nil {
				return err
			}
			rows = append(rows, row)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return rows, nil
}
