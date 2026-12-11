package legacy

// UnacceptedAgentResult describes a command which did not open a mutation journal.
func UnacceptedAgentResult(verb, phase, goal, planHash string, blocker map[string]any) map[string]any {
	counts := map[string]int{"finding_count": 0, "issue_group_count": 0, "root_action_count": 0, "affected_thread_count": 0, "artifact_count": 0, "blocked_group_count": 0, "legacy_residual_line_count": 0, "legacy_residual_unique_thread_count": 0}
	return doc{
		"schema_version": "larj.agent-result.v1", "document_type": "operation_result", "command": "agent",
		"subcommand": verb, "mode": "agent", "phase": phase, "operation_id": "unaccepted", "plan_sha256": planHash,
		"goal_status": goal, "goal_satisfied": false, "modified": false, "mutation_started": false, "counts": counts, "blockers": []doc{blocker},
	}
}
