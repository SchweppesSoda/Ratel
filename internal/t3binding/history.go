package t3binding

import (
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/t3schema"
)

const legacyEvents = "orchestration_events"
const modernEvents = "orchestration_v2_events"

func turnToolAudit(table string) string {
	if table != legacyEvents && table != modernEvents && table != v2+"turn_items" {
		return "0"
	}
	event := "1"
	if table != v2+"turn_items" {
		event = "t.event_type='turn-item.updated'"
	}
	return "(" + event + ` AND json_extract(t.payload_json,'$.type')='dynamic_tool'
      AND json_extract(t.payload_json,'$.toolName') IN (
        't3-code.t3_thread_read','mcp_t3-code_t3_thread_read','Run mcp_t3-code_t3_thread_read',
        't3-code.t3_thread_list','mcp_t3-code_t3_thread_list','Run mcp_t3-code_t3_thread_list',
        't3-code.t3_thread_search','mcp_t3-code_t3_thread_search','Run mcp_t3-code_t3_thread_search')
      AND (j.fullkey GLOB '$.input.*' OR substr(j.fullkey,1,8)='$.input[' OR
           j.fullkey GLOB '$.output.*' OR substr(j.fullkey,1,9)='$.output[')) IS TRUE`
}

func legacyField(event, key, kind, typ string) bool {
	if strings.Contains(" "+legacyEventFields[event]+" ", " "+key+" ") {
		return key != ""
	}
	if event != "turn-item.updated" {
		return false
	}
	if typ == "object" {
		return kind == "subagent" && key == "remoteChild" || kind == "user_message" && key == "linkedSender"
	}
	if typ != "text" {
		return false
	}
	switch kind {
	case "assistant_message":
		return key == "phase"
	case "command_execution":
		return key == "completionWake"
	case "secret_request":
		return strings.Contains(" delivery label reason secretStatus url ", " "+key+" ")
	}
	return false
}
func qualifyEvents(r reader) error {
	e := r.rows(`SELECT DISTINCT event_type,json_type(payload_json) AS shape FROM orchestration_events WHERE aggregate_kind='thread'`, func(row object) error {
		if legacyEventFields[str(row["event_type"])] == "" || row["shape"] != "object" {
			return unverified
		}
		return nil
	})
	if e != nil {
		return e
	}
	e = r.rows(`SELECT DISTINCT event_type,j.key AS field,j.type AS shape,
        CASE WHEN event_type='turn-item.updated' THEN json_extract(t.payload_json,'$.type') END AS kind
        FROM orchestration_events t,json_each(t.payload_json) j WHERE aggregate_kind='thread'`, func(row object) error {
		if !legacyField(str(row["event_type"]), str(row["field"]), str(row["kind"]), str(row["shape"])) {
			return unverified
		}
		return nil
	})
	if e != nil {
		return e
	}
	return r.rows(`SELECT 1 AS found FROM orchestration_events t,json_tree(t.payload_json) j
        WHERE t.aggregate_kind='thread' AND j.type!='null' AND (lower(j.key) LIKE '%resume%' OR lower(j.key) LIKE '%restore%')
        AND NOT (`+turnToolAudit(legacyEvents)+") LIMIT 1", func(object) error { return unverified })
}

type handle struct{ thread, instance, driver, id, strength string }

func (s *selection) history(r reader, project func(handle) error) error {
	if e := qualifyEvents(r); e != nil {
		return e
	}
	var handles []handle
	add := func(row object) error {
		if len(handles) >= maxRows {
			return unverified
		}
		if row["native"] != nil && str(row["native"]) == "" {
			return unverified
		}
		handles = append(handles, handle{str(row["thread_id"]), str(row["instance"]), str(row["driver"]), str(row["native"]), str(row["strength"])})
		return nil
	}
	for _, table := range []string{v2 + "context_transfers", modernEvents, legacyEvents} {
		predicate := "1"
		if table != v2+"context_transfers" {
			predicate = "t.event_type IN ('context-transfer.created','context-transfer.updated')"
		}
		if table == legacyEvents {
			predicate += " AND t.aggregate_kind='thread'"
		}
		for _, p := range []struct{ point, owner, instance string }{{"sourcePoint", "$.sourcePoint.threadId", "$.sourceProviderInstanceId"}, {"basePoint", "$.basePoint.threadId", ""}, {"resolution", "$.targetThreadId", "$.targetProviderInstanceId"}} {
			ref := "$." + p.point + ".providerThreadRef"
			instance := "NULL"
			if p.instance != "" {
				instance = "json_extract(t.payload_json,'" + p.instance + "')"
			}
			e := r.rows("SELECT DISTINCT json_type(t.payload_json,?) AS shape,json_extract(t.payload_json,?) AS thread_id,"+instance+" AS instance,json_extract(t.payload_json,?) AS driver,json_extract(t.payload_json,?) AS native,json_extract(t.payload_json,?) AS strength FROM "+table+" t WHERE ("+predicate+") AND json_type(t.payload_json,?) IS NOT NULL AND json_type(t.payload_json,?)!='null'", func(row object) error {
				if row["shape"] != "object" {
					return unverified
				}
				return add(row)
			}, ref, p.owner, ref+".driver", ref+".nativeId", ref+".strength", ref, ref)
			if e != nil {
				return e
			}
		}
	}
	for _, table := range t3schema.ThreadTables() {
		columns := map[string]bool{}
		if e := r.rows("SELECT name FROM pragma_table_info(?)", func(v object) error { columns[str(v["name"])] = true; return nil }, table); e != nil {
			return e
		}
		owner := "t.thread_id"
		filter := "1"
		instance := "NULL"
		if columns["provider_instance_id"] {
			instance = "t.provider_instance_id"
		}
		if table == v2+"subagents" {
			owner = "t.child_thread_id"
		}
		if table == legacyEvents {
			owner = "t.stream_id"
			filter = "t.aggregate_kind='thread'"
		}
		if table == legacyEvents || table == modernEvents {
			owner = "CASE WHEN t.event_type='subagent.updated' THEN json_extract(t.payload_json,'$.childThreadId') ELSE " + owner + " END"
		}
		if columns["provider"] {
			provider := "t.provider"
			if columns["driver"] {
				provider = "coalesce(nullif(t.driver,''),t.provider)"
			}
			q := "SELECT DISTINCT " + owner + " AS thread_id," + instance + " AS instance," + provider + " AS provider FROM " + table + " t WHERE " + provider + " IS NOT NULL AND (" + owner + ") IS NOT NULL"
			e := r.rows(q, func(row object) error {
				id, p, i := str(row["thread_id"]), str(row["provider"]), str(row["instance"])
				b, ok := s.stores[id]
				if !ok {
					return unverified
				}
				engineName := engine(p)
				if engineName == "" {
					t := s.data[id]
					if p != t.instance || i != "" && i != p || t.driver != p && engine(t.driver) != b.engine {
						return unverified
					}
					seen := false
					for _, pr := range t.providers {
						if pr.instance == p {
							if engine(first(pr.driver, pr.name)) != b.engine {
								return unverified
							}
							seen = true
						}
					}
					if !seen {
						return unverified
					}
					engineName = b.engine
				}
				if engineName != b.engine || engineName == "antigravity" && columns["provider_instance_id"] && i != b.instance {
					return unverified
				}
				return nil
			})
			if e != nil {
				return e
			}
		}
		if !columns["payload_json"] {
			continue
		}
		if table == legacyEvents || table == modernEvents {
			instance = "json_extract(t.payload_json,'$.providerInstanceId')"
		}
		q := "SELECT DISTINCT " + owner + " AS thread_id," + instance + ` AS instance,j.key AS ref,j.type AS shape,
           CASE WHEN j.key='nativeThreadRef' AND j.type='object' THEN json_extract(j.value,'$.driver') END AS driver,
           CASE WHEN j.key='nativeThreadRef' AND j.type='object' THEN json_extract(j.value,'$.nativeId')
             WHEN j.key='nativeThreadId' AND j.type='text' THEN j.value END AS native,
           CASE WHEN j.key='nativeThreadRef' AND j.type='object' THEN json_extract(j.value,'$.strength') END AS strength
           FROM ` + table + " t,json_tree(t.payload_json) j WHERE " + filter + " AND j.key IN ('nativeThreadRef','nativeThreadId') AND NOT (" + turnToolAudit(table) + ")"
		e := r.rows(q, func(row object) error {
			shape := str(row["shape"])
			if shape == "null" {
				return nil
			}
			if row["ref"] == "nativeThreadId" {
				if shape != "text" {
					return unverified
				}
				row["strength"] = "bare"
			} else if shape != "object" {
				return unverified
			}
			return add(row)
		})
		if e != nil {
			return e
		}
	}
	for _, p := range s.imports {
		if len(handles) >= maxRows {
			return unverified
		}
		handles = append(handles, handle{p.thread, p.instance, map[string]string{"codex": "codex", "claude": "claudeAgent"}[p.engine], p.native, "strong"})
	}
	strong := map[[2]string]bool{}
	for _, h := range handles {
		if h.strength == "strong" {
			strong[[2]string{h.thread, h.id}] = true
		}
	}
	for _, h := range handles {
		if h.strength == "bare" {
			if !strong[[2]string{h.thread, h.id}] {
				return unverified
			}
			continue
		}
		b, ok := s.stores[h.thread]
		if !ok || engine(h.driver) != b.engine || b.engine == "antigravity" && h.instance != b.instance {
			return unverified
		}
		if h.id == "" && h.strength == "none" {
			continue
		}
		if !nativeValid(h.driver, h.id) || h.strength != "strong" {
			return unverified
		}
		if project != nil {
			if err := project(h); err != nil {
				return err
			}
			continue
		}
		if b.engine == "antigravity" && len(b.acp) != 0 {
			if !b.ids[h.id] {
				if e := acpHandle(b.root, h.id); e != nil {
					return blockList{{"blocker_code": "historical_native_root_unproven", "thread_id": h.thread}}
				}
				b.ids[h.id] = true
			}
			continue
		}
		if b.ids[nativeKey(b.engine, h.id)] {
			continue
		}
		if b.imported != nil && b.imported.native == h.id && (h.instance == "" || h.instance == b.instance) {
			continue
		}
		return blockList{{"blocker_code": "historical_native_root_unproven", "thread_id": h.thread}}
	}
	return nil
}
