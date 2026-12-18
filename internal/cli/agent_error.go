package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func agentParseError(out io.Writer, args []string, err error) {
	message := err.Error()
	if len(args) > 1 && !strings.HasPrefix(args[1], "-") {
		message = strings.TrimPrefix(message, "ratel agent "+args[1]+": ")
	}
	if len(args) > 1 && !strings.HasPrefix(args[1], "-") && strings.HasPrefix(message, "ratel agent:") {
		message = fmt.Sprintf("argument agent_command: invalid choice: '%s' (choose from doctor, plan, apply, status, verify)", args[1])
	}
	blocker := map[string]any{"blocker_code": "invalid_agent_arguments", "scope": "agent_command", "severity": "error", "retryable": false,
		"remediation": "Correct the Agent command arguments and retry; no mutation was attempted.", "message": message}
	writeUnaccepted(out, "invalid", "failed", "unknown", blocker)
}

func writeUnaccepted(out io.Writer, verb, phase, goal string, blocker map[string]any) {
	result := legacy.UnacceptedAgentResult(verb, phase, goal, "", blocker)
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(result)
}

func missingDeleteOperationID() map[string]any {
	blocker := map[string]any{
		"blocker_code": "invalid_operation_scope", "scope": "operation", "severity": "error", "retryable": false,
		"message":     "delete apply requires --operation-id",
		"remediation": "Use the supported CleanupService operation interface. No change was made.",
	}
	return map[string]any{
		"schema_version": "larj.operation-result.v1", "document_type": "operation_result",
		"command": "delete", "subcommand": "apply", "phase": "failed", "operation_id": "unaccepted",
		"goal_status": "blocked", "goal_satisfied": false, "modified": false, "mutation_started": false,
		"scope": map[string]any{}, "counts": map[string]any{}, "blockers": []any{blocker},
	}
}

func cleanupUsage(command string, o Options) string {
	if len(o["cindy_orphans"]) != 0 && (last(o, "client") != "cindy" || last(o, "engine") != "codex" ||
		command != "records" && (command != "delete" || last(o, "delete_action") != "plan") ||
		len(o["cindy_root"]) != 1 || len(o["cindy_db"]) != 1 || len(o["cindy_codex_home"]) != 1 || len(o["record_id"]) == 0 ||
		len(o["cindy_only"])+len(o["cindy_controller_only"])+len(o["cindy_executor_only"])+len(o["cindy_remote_plan"])+len(o["orca_remote_plan"]) != 0) {
		return "--cindy-orphans requires records or delete plan with explicit Cindy Codex paths and record IDs"
	}
	if command != "scan" && command != "clean" && command != "purge" {
		return ""
	}
	for _, provider := range []struct{ key, name string }{{"pi", "Pi Agent"}, {"claude", "Claude Code"}} {
		for _, platform := range o["platform"] {
			if platform == provider.key {
				return fmt.Sprintf("%s supports records and delete only. scan/clean/purge do not support --platform %s.", provider.name, provider.key)
			}
		}
	}
	if command == "purge" {
		if len(o["thread_id"]) > 0 {
			return "purge processes all eligible anomalies. Use clean to select individual threads."
		}
		if last(o, "yes") != "true" || last(o, "clients_closed") != "true" {
			return "Close the affected clients before batch cleanup. Supply both --yes and --clients-closed."
		}
	}
	return ""
}
