package connection

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// Report the first unqualified exact member before any batch can be admitted.
func runPaseoBatch(root string, ids []string, o map[string][]string, timeout int) (doc, int) {
	result := doc{"schema_version": "lam.paseo-batch-result.v1", "command": "delete", "subcommand": "run", "scope": doc{"client": "paseo", "paseo_only": true, "record_ids": ids}, "goal_status": "blocked", "goal_satisfied": false, "modified": false, "mutation_started": false, "plans": []any{}, "results": []any{}, "blockers": []any{}}
	fail := func(e error) (doc, int) { result["blockers"] = []doc{paseoBlock(e)}; return result, 1 }
	if paseoOpArg(o, "operation_id") != "" {
		return fail(code("paseo_batch_requires_individual_ids"))
	}
	output := paseoOpArg(o, "out")
	if output != "" {
		var e error
		output, e = filepath.Abs(output)
		if e != nil || hostfs.Local(output) == "" || !unusedPaseoOutput(output) {
			return fail(code("paseo_batch_output_unavailable"))
		}
		if rel, e := filepath.Rel(root, output); e == nil && (rel == "." || filepath.IsLocal(rel)) {
			return fail(code("paseo_plan_path_overlaps_profile"))
		}
	}

	for i, id := range ids {
		dest := ""
		if output != "" {
			dest = strings.TrimSuffix(output, filepath.Ext(output)) + fmt.Sprintf(".%d.plan.json", i+1)
		}
		p, e := makePaseoPlan(root, id, "", dest, timeout)
		if e != nil {
			return fail(e)
		}
		result["plans"] = append(result["plans"].([]any), p)
		if p["goal_status"] != "ready" {
			result["blockers"] = p["blockers"]
			return result, 1
		}
	}
	return fail(code(paseoNoConditional))
}
