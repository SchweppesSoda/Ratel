package cli

import (
	"os"
	"path/filepath"
	"slices"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/native"
	"github.com/SchweppesSoda/Ratel/internal/records"
)

// Legacy records combines native conversations with independent Pi and Claude
// catalogs. A discovered frontend with no validated reference projection makes
// the combined inventory partial, even if the native stores can be read.
func combinedRead(command string, opts map[string][]string) (map[string]any, int) {
	type row = map[string]any
	result := row{"command": command, "errors": []row{}, "count": 0}
	if command == "scan" {
		result["findings"], result["conversations"] = []row{}, []row{}
	} else {
		result["schema_version"], result["total_count"] = 1, 0
		result["records"], result["unmapped_frontend_sessions"] = []row{}, []row{}
	}
	code := 0
	failure := func(source, message string) {
		result["errors"] = append(result["errors"].([]row), row{"platform": source, "message": message, "error_type": "AdapterScanError", "codex_home": nil})
		code = 1
	}
	platforms := opts["platform"]
	all := len(platforms) == 0 || slices.Contains(platforms, "all")
	wants := func(p string) bool { return all || slices.Contains(platforms, p) }
	scoped := make(map[string][]string, len(opts))
	for k, v := range opts {
		scoped[k] = v
	}
	for _, p := range platforms {
		switch p {
		case "all", "native", "codex-native", "pi", "claude", "cindy":
		default:
			failure(p, "The combined catalog cannot establish this frontend's native ownership.")
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		failure("discovery", err.Error())
		return result, code
	}
	path := last(opts, "codex_home")
	if path == "" {
		path = os.Getenv("CODEX_HOME")
	}
	if path == "" {
		path = filepath.Join(home, ".codex")
	}
	nativeSelected := wants("native") || wants("codex-native")
	if nativeSelected && hostfs.NewProbe().Inspect(path, "native session catalog", "dir").Status != "missing" {
		scoped["platform"] = []string{"native"}
		v, rc := native.Run([]string{command}, scoped)
		report, _ := v.(row)
		if _, ok := report["count"].(int); ok {
			if earlier := result["errors"].([]row); len(earlier) > 0 {
				report["errors"] = append(earlier, report["errors"].([]row)...)
			}
			result = report
		} else {
			msg, _ := report["error"].(string)
			if msg == "" {
				msg = "Native catalog is incomplete."
			}
			failure("native", msg)
		}
		if rc != 0 {
			code = rc
		}
	}
	var unbound string
	if nativeSelected || wants("cindy") || wants("pi") || wants("claude") {
		guards := make(map[string][]string)
		for k, v := range opts {
			if k != "codex_home" && k != "codex_bin" {
				guards[k] = v
			}
		}
		if e := records.CheckFrontendRoots(guards, home); e != nil {
			unbound = e.Error()
		}
		if nativeSelected && hostfs.NewProbe().Inspect(filepath.Join(path, ".orca-managed-home"), "Orca ownership marker", "file").Status != "missing" {
			unbound = "The selected native store has an unqualified Orca ownership marker."
		}
		if unbound != "" {
			failure("live-reference-guard", unbound)
			if rows, ok := result["records"].([]row); ok {
				for _, r := range rows {
					r["deletable"], r["cascade_unknown"] = false, true
					b, _ := r["blockers"].([]string)
					r["blockers"] = append(b, unbound)
					c, _ := r["blocker_codes"].([]string)
					r["blocker_codes"] = append(c, "frontend_inventory_incomplete")
				}
			}
		}
	}
	if command != "records" {
		return result, code
	}
	total, _ := result["count"].(int)
	delete(scoped, "thread_id") // This selector applies to Codex conversations in the combined legacy command.
	for _, p := range []string{"pi", "claude"} {
		if !wants(p) {
			continue
		}
		scoped["platform"] = []string{p}
		v, rc := records.Run([]string{"records"}, scoped)
		part, _ := v.(row)
		n, ok := part[p+"_count"].(int)
		if !ok {
			failure(p, "Provider inventory could not be qualified.")
			continue
		}
		for _, k := range []string{"_count", "_sessions", "_failures", "_frontend_only_references"} {
			if val, ok := part[p+k]; ok {
				result[p+k] = val
			}
		}
		if unbound != "" {
			if rows, ok := result[p+"_sessions"].([]row); ok {
				for _, r := range rows {
					r["deletable"] = false
					b, _ := r["blockers"].([]string)
					r["blockers"] = append(b, unbound)
				}
			}
		}
		total += n
		if rc != 0 {
			code = rc
		}
	}
	result["total_count"] = total
	return result, code
}
