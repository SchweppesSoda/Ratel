package readview

import (
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
)

func classification(r doc) string {
	line := label(r, "", "lineage_status")
	summary := obj(r["summary"])
	if line == "" && (summary["is_subagent"] == true || len(list(summary["parent_thread_ids"])) > 0) {
		line = "unknown"
	}
	native := r["artifact_present"] == true
	front := len(rows(r["frontend_sessions"])) > 0
	switch {
	case native && line == "missing_parent":
		return "orphan_native"
	case line == "unknown" || line == "conflict":
		return "broken_relation"
	case r["legacy_indexed"] == true && !native:
		return "stale_index"
	case native && (front || line == "known"):
		return "healthy"
	case native:
		return "orphan_native"
	case front:
		return "orphan_frontend"
	default:
		return "healthy"
	}
}
func (s *streams) nativeRecords(d doc, n int) {
	records, unmapped := rows(d["records"]), rows(d["unmapped_frontend_sessions"])
	s.print("Session inventory: %d Codex conversations, %d unmapped frontend records.\n", len(records), len(unmapped))
	show, hidden := visible(records, n)
	homes := []string{}
	group := map[string][]doc{}
	for _, r := range show {
		h := str(r["codex_home"])
		if _, ok := group[h]; !ok {
			homes = append(homes, h)
		}
		group[h] = append(group[h], r)
	}
	for _, h := range homes {
		s.print("\nCodex home: %s\n", display(h, 220))
		for _, r := range group[h] {
			s.conversation(r)
		}
	}
	if hidden > 0 {
		s.print("... %d additional conversations. Use --json or increase --limit.\n", hidden)
	}
	if len(unmapped) > 0 {
		s.print("\nUnassigned or invalid frontend mappings (protected):\n")
		show, hidden = visible(unmapped, n)
		for _, f := range show {
			s.print("  - %s session=%s status=%s db=%s\n", display(label(f, "frontend", "platform"), 160), display(label(f, "-", "platform_session_id", "session_id"), 0), display(label(f, "unknown", "status"), 160), display(label(f, "-", "platform_db", "database"), 180))
		}
		if hidden > 0 {
			s.print("  ... %d omitted.\n", hidden)
		}
	}
	for _, f := range rows(d["errors"]) {
		s.diagnostic("Could not read inventory source: %s: %s\n", display(label(f, "unknown", "platform", "source"), 160), human(str(f["message"])))
	}
}
func (s *streams) conversation(r doc) {
	m := obj(r["summary"])
	s.print("  - %s  [%s]\n    ID: %s\n", display(label(m, "(untitled conversation)", "display_name", "name", "title"), 160), display(label(m, "unknown project", "project_label"), 160), display(r["thread_id"], 0))
	if m["cwd"] != nil && m["cwd"] != "" {
		s.print("    Working directory: %s\n", display(m["cwd"], 220))
	}
	s.print("    Codex state: indexed=%s, legacy_indexed=%s, rollouts=%d, archived=%s, artifacts=%s\n", yes(r["indexed"]), yes(r["legacy_indexed"]), len(rows(r["rollouts"])), label(m, "unknown", "archived"), yes(r["artifact_present"]))
	s.print("    Finding: %s\n", classification(r))
	if src := str(m["originator"]); src != "" {
		s.print("    Source: %s\n", display(src, 160))
	}
	children := []string{}
	for _, v := range list(r["descendant_thread_ids"]) {
		children = append(children, display(v, 0))
	}
	if len(children) > 0 {
		s.print("    Permanent deletion cascades to %d child conversations: %s\n", len(children), strings.Join(children, ", "))
	}
	if r["cascade_unknown"] == true {
		s.print("    The complete cascade could not be established. Deletion blocked.\n")
	}
	for _, f := range rows(r["frontend_sessions"]) {
		s.print("    Frontend references (retained): %s session=%s status=%s live=%s\n", display(label(f, "frontend", "platform"), 160), display(label(f, "-", "platform_session_id", "session_id"), 0), display(label(f, "unknown", "status"), 160), yes(field(f, "is_live", "live")))
	}
	blockers := []string{}
	for _, v := range list(r["blockers"]) {
		blockers = append(blockers, human(str(v)))
	}
	if len(blockers) > 0 {
		s.print("    Deletion blocked: %s\n", strings.Join(blockers, "; "))
	} else if field(r, "delete_supported", "deletable") == true {
		s.print("    Action ID: %s\n", display(r["action_id"], 0))
	} else {
		s.print("    Deletion blocked. No verified SQLite thread row or rollout.\n")
	}
}

var explanation = map[string]string{"unreferenced": "No observed Cindy session uses this session", "deleted_frontend_reference": "Only deleted Cindy rows refer to this session", "live_current_reference": "An active Cindy session currently uses this session", "live_historical_reference": "An active Cindy session retains this as historical or derived history", "frontend_only": "Cindy still references a missing local session file", "inventory_incomplete": "Cindy inventory was incomplete. Session use is unknown"}

func usage(class string) string {
	if s, ok := explanation[class]; ok {
		return s
	}
	return "Cindy usage is unverified"
}
func reason(raw string) string {
	translations := [][2]string{
		{"currently references this pi session", "An active Cindy session uses this Pi session"}, {"historically references this pi session", "An active Cindy session retains this Pi session in its history"}, {"retains a historical reference to this pi session", "An active Cindy session retains this Pi session in its history"}, {"current active session", "Pi identifies this session as an active writer"}, {"session id is duplicated", "Several files have the same Pi session ID"}, {"frontend reference has no local claude transcript", "Cindy still references a missing local Claude session"}, {"live_current_reference", "An active Cindy session uses this Claude session"}, {"live_historical_reference", "An active Cindy session retains this Claude session in its history"}, {"pi_session_file identifies this as the current active session", "Pi identifies this session as an active writer"}, {"unable to establish physical identity", "The physical session file location could not be verified"}, {"unable to establish physical ownership", "Ownership of the physical session directory could not be verified"},
	}
	lower := strings.ToLower(raw)
	for _, pair := range translations {
		if strings.Contains(lower, pair[0]) {
			return pair[1]
		}
	}
	for _, r := range raw {
		if r >= 0x3400 && r <= 0x9fff {
			return human(raw)
		}
	}
	return "Session inventory contains errors that prevent scope verification"
}
func piPath(r doc) string { return label(r, label(obj(r["file"]), "-", "path"), "path") }
func pathKey(s string) string {
	v := filepath.Clean(s)
	if runtime.GOOS == "windows" {
		v = strings.ToLower(v)
	}
	return v
}
func (s *streams) sessions(engine string, d doc, n int) {
	pi := engine == "pi"
	records := rows(d[engine+"_sessions"])
	sort.SliceStable(records, func(i, j int) bool {
		if pi {
			return pathKey(piPath(records[i])) < pathKey(piPath(records[j]))
		}
		a, b := pathKey(str(records[i]["config_dir"])), pathKey(str(records[j]["config_dir"]))
		if a != b {
			return a < b
		}
		return str(records[i]["session_id"]) < str(records[j]["session_id"])
	})
	heading := "Claude Code"
	term := "Claude"
	if pi {
		heading = "Pi Agent"
		term = "Pi"
	}
	s.print("\n%s sessions: %d (read-only metadata).\n", heading, len(records))
	show, hidden := visible(records, n)
	for _, r := range show {
		s.print("  - Session ID: %s\n", display(label(r, "-", "session_id"), 0))
		class := label(r, "unreferenced", "classification", "reference_classification")
		if pi {
			class = label(r, "unreferenced", "reference_classification", "classification")
			s.print("    Session file: %s\n", display(piPath(r), 220))
			if r["timestamp"] != nil && r["timestamp"] != "" {
				s.print("    Time: %s\n", display(r["timestamp"], 160))
			}
			if r["cwd"] != nil && r["cwd"] != "" {
				s.print("    Working directory: %s\n", display(r["cwd"], 220))
			}
			storage := map[string]string{"standalone": "Standalone Pi Agent directory", "cindy": "Pi Agent data in the Cindy profile"}[label(r, "standalone", "storage_kind")]
			if storage == "" {
				storage = "Unverified, review required"
			}
			s.print("    Storage: %s\n    Cindy usage: %s\n", storage, usage(class))
			if r["cindy_profile_root"] != nil && r["cindy_profile_root"] != "" {
				s.print("    Cindy profile: %s\n", display(r["cindy_profile_root"], 220))
			}
		} else {
			s.print("    Claude profile: %s\n    Cindy usage: %s\n    Local session files: %d files\n", display(label(r, "-", "config_dir"), 220), usage(class), len(list(r["transcript_paths"])))
		}
		eligible := field(r, "deletable", "delete_supported") == true
		eligibility := "Deletion blocked"
		if eligible {
			eligibility = "Eligible for selection"
		}
		if class == "frontend_only" {
			eligibility = "No file to delete"
		}
		s.print("    Deletion eligibility: %s\n", eligibility)
		if !eligible {
			blockers := list(r["blockers"])
			if len(blockers) == 0 {
				blockers = []any{usage(class)}
			}
			seen := map[string]bool{}
			for _, v := range blockers {
				msg := reason(str(v))
				if !seen[msg] {
					s.print("      Blocker: %s\n", msg)
					seen[msg] = true
				}
			}
		}
		if eligible && r["action_id"] != nil && r["action_id"] != "" {
			s.print("    Action ID: %s\n", display(r["action_id"], 0))
		}
	}
	if pi {
		refs := rows(d["pi_frontend_only_references"])
		if len(refs) > 0 {
			s.print("  Cindy Pi references without local files: %d.\n", len(refs))
			rshow, rhidden := visible(refs, n)
			for _, r := range rshow {
				class := "deleted_frontend_reference"
				if field(r, "is_live", "live") == true {
					class = "live_current_reference"
					if slices.Contains([]string{"historical", "agent_switch", "switch", "parked"}, label(r, "current", "reference_kind")) {
						class = "live_historical_reference"
					}
				}
				s.print("    - Session ID: %s\n      Cindy profile: %s\n      Cindy usage: %s\n      The local Pi session file is missing.\n      There is no file to delete.\n", display(label(r, "-", "native_session_id"), 0), display(label(r, "-", "profile_root"), 180), usage(class))
			}
			if rhidden > 0 {
				s.print("    ... %d additional Cindy references without local files.\n", rhidden)
			}
		}
	}
	if hidden > 0 {
		s.print("  ... %d additional %s sessions. Use --json or increase --limit.\n", hidden, term)
	}
	for _, f := range rows(d[engine+"_failures"]) {
		s.diagnostic("Could not read %s inventory: %s\n", map[bool]string{true: "Pi", false: "Claude Code"}[pi], reason(label(f, fmt.Sprint(f), "message")))
	}
}
