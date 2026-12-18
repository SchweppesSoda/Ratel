package readview

import (
	"strings"
)

var problems = map[string]string{
	"index_missing_rollout":           "The conversation index refers to a missing rollout",
	"rollout_missing_index":           "The rollout has no index entry",
	"duplicate_rollout":               "Multiple rollouts have the same conversation ID",
	"index_rollout_path_mismatch":     "The indexed rollout path differs from its physical location",
	"index_rollout_metadata_mismatch": "The index and rollout contain different conversation IDs",
	"orphaned_subagent_thread":        "The parent of this child conversation is missing",
	"residual_spawn_edge":             "The relation refers to a missing conversation",
	"legacy_index_only":               "The legacy index entry has no rollout",
	"frontend_deleted_reference":      "The deleted frontend conversation still references Codex history",
	"desktop_state_orphan":            "Codex Desktop still has catalog or UI state for the deleted thread",
}

func (s *streams) scanErrors(d doc) {
	for _, v := range rows(d["errors"]) {
		s.diagnostic("Error: %s: %s: %s\n", display(v["platform"], 160), display(v["error_type"], 160), human(str(v["message"])))
	}
}
func (s *streams) scan(d doc, limit int) {
	findings := rows(d["findings"])
	if _, ok := d["findings"]; !ok && len(rows(d["blockers"])) > 0 {
		s.blockers(d)
		return
	}
	if len(findings) == 0 {
		s.print("No Codex conversation consistency findings.\n")
		s.scanErrors(d)
		return
	}
	s.print("Found %d Codex conversation consistency findings.\n", len(findings))
	s.print("%-9s %-16s %-24s %-18s %-16s findings\n", "Source", "Conversation", "Session title", "Project", "Existing data")
	type id struct{ home, thread string }
	summaries := map[id]doc{}
	for _, c := range rows(d["conversations"]) {
		summaries[id{pathKey(str(c["codex_home"])), str(obj(c["target"])["thread_id"])}] = obj(c["summary"])
	}
	visible, hidden := visible(findings, limit)
	for _, f := range visible {
		summary := summaries[id{pathKey(str(f["codex_home"])), str(f["thread_id"])}]
		detail := obj(f["details"])
		kind := str(detail["finding_type"])
		if kind == "" && strings.EqualFold(str(f["platform"]), "cindy") {
			kind = "frontend_deleted_reference"
		}
		problem := problems[kind]
		if problem == "" {
			problem = human(str(f["reason"]))
		}
		parts := []string{}
		if f["rollout"] != nil {
			parts = append(parts, "rollout")
		}
		if f["codex_indexed"] == true {
			parts = append(parts, "index entry")
		}
		if detail["diagnostic_artifact_present"] == true {
			parts = append(parts, "diagnostics")
		}
		data := strings.Join(parts, ", ")
		if data == "" {
			data = "none"
		}
		s.print("%-9s %-16s %-24s %-18s %-16s %s\n", display(f["platform"], 160), shortID(str(f["thread_id"])), display(summary["display_name"], 22), display(summary["project_label"], 16), data, problem)
		if summary != nil {
			s.print("          Directory: %s\n", display(summary["cwd"], 220))
		}
	}
	if hidden > 0 {
		s.print("... %d additional findings. Use --json or increase --limit.\n", hidden)
	}
	s.scanErrors(d)
}
