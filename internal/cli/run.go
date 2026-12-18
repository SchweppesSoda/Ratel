package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/agy"
	"github.com/SchweppesSoda/Ratel/internal/cindyrecords"
	"github.com/SchweppesSoda/Ratel/internal/connection"
	"github.com/SchweppesSoda/Ratel/internal/environment"
	"github.com/SchweppesSoda/Ratel/internal/frontrecords"
	"github.com/SchweppesSoda/Ratel/internal/gui"
	"github.com/SchweppesSoda/Ratel/internal/herdrrecords"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/magpie"
	"github.com/SchweppesSoda/Ratel/internal/maintenance"
	"github.com/SchweppesSoda/Ratel/internal/memory"
	"github.com/SchweppesSoda/Ratel/internal/native"
	"github.com/SchweppesSoda/Ratel/internal/orcarecords"
	"github.com/SchweppesSoda/Ratel/internal/readview"
	"github.com/SchweppesSoda/Ratel/internal/records"
	"github.com/SchweppesSoda/Ratel/internal/remote"
	"github.com/SchweppesSoda/Ratel/internal/skillmgr"
	"github.com/SchweppesSoda/Ratel/internal/t3binding"
)

const Version = "0.1.0"

var routes = []string{"describe", "resources", "environment inventory", "environment doctor",
	"environment cindy-memory inspect", "environment cindy-memory export",
	"environment claude-connect prepare", "environment claude-connect apply",
	"environment claude-import prepare", "environment claude-import apply", "environment claude-import verify",
	"environment paseo-cleanup prepare", "environment t3-cleanup prepare", "environment magpie-cleanup prepare",
	"records", "scan", "clean", "purge", "gui", "agent doctor", "agent plan", "agent apply", "agent status", "agent verify", "delete", "maintenance inventory", "maintenance space",
	"maintenance plan", "maintenance apply", "maintenance run", "maintenance status", "maintenance verify",
	"state inventory", "state cleanup", "operation status", "operation verify",
	"skills explain", "skills clients detect", "skills clients capture", "skills clients capture-binding", "skills clients verify",
	"skills audit", "skills doctor", "skills recover",
	"remote doctor", "remote records", "remote plan", "remote apply", "remote status", "remote verify"}

func resources() (map[string]any, error) {
	exe, e := os.Executable()
	if e != nil {
		return nil, e
	}
	exe, e = filepath.EvalSymlinks(exe)
	if e != nil {
		return nil, e
	}
	dir := filepath.Dir(exe)
	for _, root := range []string{filepath.Join(dir, "share", "ratel"), dir} {
		docs := filepath.Join(root, "docs", "agent-operation-contract.md")
		schema := filepath.Join(root, "schemas", "client-model.schema.json")
		// A binary built at the checkout root uses the same schema as go:embed.
		if _, err := os.Stat(schema); root == dir && os.IsNotExist(err) {
			schema = filepath.Join(root, "internal", "skillmgr", "client-model.schema.json")
		}
		skills := map[string]string{}
		files := []string{docs, schema}
		for _, name := range []string{"agent-management", "agent-auth-management", "skill-management"} {
			skills[name] = filepath.Join(root, "skills", name)
			files = append(files, filepath.Join(skills[name], "SKILL.md"))
		}
		valid := true
		for _, p := range files {
			if info, err := os.Stat(p); err != nil || !info.Mode().IsRegular() {
				valid = false
				break
			}
		}
		if valid {
			return map[string]any{"root": root, "skills": skills, "operationContract": docs, "clientSchema": schema}, nil
		}
	}
	return nil, fmt.Errorf("Ratel resources are incomplete beside %s", exe)
}
func output(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// Parse failures can precede --format json. Match the original argv even
// when a later format overrides normal output.
func jsonErrorsRequested(args []string) bool {
	for i, arg := range args {
		if arg == "--json" || arg == "--format=json" || arg == "--format" && i+1 < len(args) && args[i+1] == "json" {
			return true
		}
	}
	return false
}

func Main(args []string, stdin io.Reader, out, errOut io.Writer) int {
	if len(args) == 1 && args[0] == "remote-worker" {
		return remote.Worker(stdin, out, jointOperation)
	}
	if len(args) == 1 && args[0] == "--version" {
		fmt.Fprintln(out, Version)
		return 0
	}
	root, e := tree(routes)
	if e != nil {
		fmt.Fprintln(errOut, e)
		return 1
	}
	cmd, opts, e := parse(root, args)
	if e != nil {
		if len(args) > 0 && args[0] == "agent" && !strings.HasPrefix(e.Error(), "ratel: unrecognized arguments:") {
			agentParseError(out, args, e)
			return 1
		}
		fmt.Fprintln(errOut, e)
		if jsonErrorsRequested(args) {
			_ = output(out, map[string]any{"schema_version": "ratel.error.v1", "status": "invalid_arguments", "mutation_started": false, "message": e.Error(), "next_step": "Correct the arguments using ratel describe --json."})
		}
		return 2
	}
	if last(opts, "help") == "true" {
		help(out, cmd)
		return 0
	}
	if cmd == root && len(opts["version"]) > 0 {
		fmt.Fprintln(out, Version)
		return 0
	}
	words := strings.Fields(cmd.Program)[1:]
	if cmd.Program == "ratel agent apply" && last(opts, "authorized_plan_sha256") == "" {
		blocker := map[string]any{"blocker_code": "authorization_hash_required", "scope": "plan", "severity": "error", "retryable": true, "remediation": "Pass the exact plan_sha256 as --authorized-plan-sha256."}
		writeUnaccepted(out, "apply", "preflight", "blocked", blocker)
		return 3
	}
	if msg := cleanupUsage(words[0], opts); msg != "" {
		if last(opts, "json") == "true" || last(opts, "format") == "json" {
			_ = output(out, map[string]any{"command": words[0], "error": map[string]string{"type": "RuntimeError", "message": msg}})
		} else {
			fmt.Fprintln(errOut, "Error: RuntimeError:", msg)
		}
		return 1
	}
	progress := readview.Start(words[0], opts, errOut)
	operationProgress := readview.NativeProgress(words, opts, errOut)
	var result any
	code := 0
	for _, operation := range []func([]string, Options) (any, int, bool){
		remote.ControllerOperation,
		jointOperation,
		cindyrecords.ControllerOperation, orcarecords.ControllerOperation,
		t3binding.DeleteOperation, connection.PaseoOperation, agy.Operation,
		native.HerdrBoundOperation, native.Operation, records.Operation, frontrecords.DeleteOperation,
	} {
		if value, rc, handled := operation(words, opts); handled {
			operationProgress.EndOperation(value, rc)
			if err := output(out, value); err != nil {
				fmt.Fprintln(errOut, err)
				return 1
			}
			return rc
		}
	}
	switch words[0] {
	case "gui":
		return gui.Run(opts, errOut)
	case "agent", "scan", "clean", "purge":
		if words[0] == "scan" && last(opts, "client") == "" && (len(opts["platform"]) == 0 || slices.Contains(opts["platform"], "all")) {
			result, code = combinedRead("scan", opts)
		} else if words[0] == "agent" && (words[1] == "status" || words[1] == "verify") {
			result, code = legacy.AgentQuery(words[1], opts)
		} else {
			result, code = native.Run(words, opts)
		}
	case "delete":
		if last(opts, "delete_action") == "apply" && last(opts, "operation_id") == "" {
			result = missingDeleteOperationID()
			code = 3
		} else if last(opts, "delete_action") == "plan" && last(opts, "client") == "herdr" && last(opts, "herdr_bindings") != "" {
			result, code = native.Run(words, opts)
		} else if len(opts["delete_action"]) > 0 || last(opts, "client") != "" {
			result = map[string]any{"command": "delete", "goal_status": "blocked", "modified": false, "mutation_started": false, "error": "operation planner unavailable for this scope"}
			code = 1
		} else if slices.Contains(opts["platform"], "native") || slices.Contains(opts["platform"], "codex-native") {
			result, code = native.Run(words, opts)
		} else {
			result, code = records.Run(words, opts)
		}
	case "records":
		if len(opts["include_titles"]) > 0 && last(opts, "client") != "t3code" {
			result = map[string]any{"command": "records", "error": map[string]any{"type": "ValueError", "message": "--include-titles requires --client t3code"}}
			code = 1
			break
		}
		if last(opts, "client") == "" && (len(opts["platform"]) != 1 || slices.Contains(opts["platform"], "all")) {
			result, code = combinedRead("records", opts)
		} else if last(opts, "client") == "antigravity" {
			result, code = agy.Records(opts)
		} else if last(opts, "client") == "cindy" {
			result, code = cindyrecords.Records(opts)
		} else if last(opts, "client") == "herdr" {
			result, code = herdrrecords.Run(opts)
		} else if last(opts, "client") == "orca" {
			result, code = orcarecords.Run(opts)
		} else if client := last(opts, "client"); client == "t3code" || client == "paseo" || client == "qwenwork" || client == "workbuddy" {
			result, code = frontrecords.Run(words, opts)
		} else if last(opts, "client") == "native" || last(opts, "client") == "codex-native" ||
			slices.Contains(opts["platform"], "native") || slices.Contains(opts["platform"], "codex-native") {
			result, code = native.Run(words, opts)
		} else {
			result, code = records.Run(words, opts)
		}
	case "maintenance":
		result, code = maintenance.Run(words, opts)
	case "skills":
		result, code = skillmgr.RunCLI(words, opts, out, errOut, jsonErrorsRequested(args))
		if result == nil {
			return code
		}
	case "remote":
		result, code = remote.Run(words, opts)
	case "operation", "state":
		result, code = legacy.Run(words, opts)
	case "describe", "resources":
		res, e := resources()
		if e != nil {
			fmt.Fprintln(errOut, e)
			return 1
		}
		result = res
		if words[0] == "describe" {
			result = struct {
				*Command
				Schema    string `json:"schema_version"`
				Version   string `json:"version"`
				Resources any    `json:"resources"`
			}{root, "ratel.commands.v1", Version, res}
		}
	case "environment":
		if words[1] == "magpie-cleanup" {
			result, code = magpie.Run(opts)
			break
		}
		if words[1] == "t3-cleanup" {
			result, code = t3binding.Run(opts)
			break
		}
		if words[1] == "paseo-cleanup" {
			result, code = connection.PaseoCleanup(last(opts, "paseo_root"), last(opts, "out"))
			break
		}
		if words[1] == "claude-import" {
			result, code = connection.Import(words[2], opts)
			break
		}
		if words[1] == "claude-connect" {
			result, code = connection.Run(words[2], opts)
			break
		}
		if words[1] == "cindy-memory" {
			result, code = memory.Run(words[2], last(opts, "maker_memory_root"), last(opts, "project"), last(opts, "out"), opts["shard"])
			break
		}
		o := environment.Options{Home: last(opts, "home"), AppData: last(opts, "appdata"), LocalAppData: last(opts, "local_appdata"), Clients: opts["client"]}
		if vs := opts["path_value"]; len(vs) > 0 {
			o.PathValue = &vs[len(vs)-1]
		}
		r := environment.Collect(o)
		if words[1] == "doctor" {
			r["schema_version"] = "larj.environment-doctor.v1"
			r["status"] = environment.Doctor(r)
			if r["status"] == "error" {
				code = 1
			}
		}
		if len(opts["json"]) == 0 {
			environment.Render(out, r)
			return code
		}
		result = r
	default:
		fmt.Fprintln(errOut, "No dispatcher for", cmd.Program)
		return 1
	}
	operationProgress.EndOperation(result, code)
	if rendered, err := readview.Finish(words[0], opts, result, code, out, errOut, progress); err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	} else if rendered {
		return code
	}
	if e := output(out, result); e != nil {
		fmt.Fprintln(errOut, e)
		return 1
	}
	return code
}
