package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const shellMarker = "lam-remote-shell-ok"
const probeLimit = 16 << 10

type transport func(string, string, []byte, time.Duration, int) (int, []byte, error)

type cappedOutput struct {
	bytes.Buffer
	limit    int
	overflow bool
}

func (w *cappedOutput) Write(data []byte) (int, error) {
	size := len(data)
	if available := w.limit - w.Len(); size > available {
		w.overflow = true
		data = data[:available]
	}
	w.Buffer.Write(data)
	return size, nil
}

func ssh(host, command string, body []byte, timeout time.Duration, limit int) (int, []byte, error) {
	if !hostPattern.MatchString(host) || !oneOf(command, "ratel --version", "ratel remote-worker", "echo "+shellMarker) {
		return 1, nil, errors.New("remote_request_invalid")
	}
	ctx := context.Background()
	var cancel context.CancelFunc
	args := []string{"-T", "-oBatchMode=yes", "-oStrictHostKeyChecking=yes", "-oClearAllForwardings=yes", "-oForwardAgent=no", "-oConnectTimeout=15", "-oServerAliveInterval=15", "-oServerAliveCountMax=3"}
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
		args = append(args, "-oUpdateHostKeys=no")
	}
	args = append(args, "--", host, command)
	child := exec.CommandContext(ctx, "ssh", args...)
	var stdout cappedOutput
	stdout.limit = limit
	child.Stdin = bytes.NewReader(body)
	child.Stderr = io.Discard
	// Keep WriterTo/ReaderFrom fast paths from bypassing the byte bound.
	child.Stdout = struct{ io.Writer }{&stdout}
	err := child.Run()
	if ctx.Err() != nil {
		return 1, nil, ctx.Err()
	}
	if stdout.overflow {
		return 1, nil, errors.New("remote_response_too_large")
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), stdout.Bytes(), nil
	}
	if err != nil {
		return 1, nil, err
	}
	return 0, stdout.Bytes(), nil
}

func connectionFailure(q object) (object, int) {
	out := object{"error": "remote_request_or_connection_unverified", "destination": q["destination"], "operation_id": q["operation_id"], "goal_status": "blocked"}
	if q["verb"] == "apply" {
		out["goal_status"] = "unknown"
	}
	return out, 1
}

func pendingOperation(fact object) bool {
	if fact["goal_status"] != "ready" || fact["modified"] != false || fact["mutation_started"] != false {
		return false
	}
	batches := sessionItems(fact, "batches")
	seen := map[string]bool{}
	for _, item := range batches {
		b := sessionMap(item)
		id := str(b["child_operation_id"])
		if id == "" || seen[id] || b["status"] != "pending" || b["modified"] == true || b["mutation_started"] == true {
			return false
		}
		seen[id] = true
	}
	return len(batches) > 0
}

// Both observations read the same frozen parent. Its child list is ordered
// in the plan, and each completed batch remains part of its history.
func historyRegression(previous, current object) string {
	lostMutation := func(a, b object) bool {
		return a["modified"] == true && b["modified"] != true ||
			a["mutation_started"] == true && b["mutation_started"] != true
	}
	before, after := sessionItems(previous, "batches"), sessionItems(current, "batches")
	if lostMutation(previous, current) {
		return "history_regressed"
	}
	if len(before) != len(after) {
		return "batch_regressed"
	}
	for i, item := range before {
		a, b := sessionMap(item), sessionMap(after[i])
		wasComplete := a["status"] == "complete" || a["previously_completed"] == true
		stillRecorded := b["status"] == "complete" || b["previously_completed"] == true
		if str(a["child_operation_id"]) == "" || a["child_operation_id"] != b["child_operation_id"] ||
			wasComplete && !stillRecorded || lostMutation(a, b) {
			return "batch_regressed"
		}
	}
	return ""
}

func operationReplyMatches(q, previous, reply object, code int) bool {
	r := sessionMap(reply["result"])
	if r["operation_id"] != q["operation_id"] || r["plan_sha256"] != previous["plan_sha256"] || historyRegression(previous, r) != "" {
		return false
	}
	// A failed fresh inventory can include a successful historical receipt.
	if code != 0 && reply["goal_status"] != "complete" {
		return true
	}
	if str(r["goal_status"]) == "" || str(r["goal_status"]) != str(reply["goal_status"]) {
		return false
	}
	if reply["goal_status"] != "complete" {
		return true
	}
	batches := sessionItems(r, "batches")
	for _, item := range batches {
		if sessionMap(item)["status"] != "complete" {
			return false
		}
	}
	return code == 0 && len(batches) > 0 && r["mutation_started"] == true && r["modified"] == true
}

func exchange(q object, via transport, executor bool) (object, int) {
	if err := validate(q, executor); err != nil {
		return object{"error": err.Error(), "destination": q["destination"], "goal_status": "blocked"}, 1
	}
	body, err := canonical(q)
	if err != nil || len(body) > maxRequest {
		return object{"error": "remote_request_too_large", "destination": q["destination"], "goal_status": "blocked"}, 1
	}
	var reply object
	var code int
	var raw []byte
	if (q["destination"] == localOwner) || executor {
		raw, code, err = readFrame(body, q["destination"] == localOwner, executor, nil)
	} else {
		timeout, limit := time.Duration(0), maxReply
		if q["verb"] == "doctor" {
			timeout = 20 * time.Second
			limit = probeLimit
		}
		// A single SSH invocation owns this request. An apply transport error
		// is reported as unknown; reconciliation uses the original operation ID.
		code, raw, err = via(str(q["destination"]), "ratel remote-worker", body, timeout, limit)
	}
	if err == nil {
		reply, err = decode(raw)
	}
	if err != nil || str(reply["protocol"]) != protocol || str(reply["request_sha256"]) != digest(q) || str(reply["destination"]) != str(q["destination"]) || has(q, "operation_id") && str(reply["operation_id"]) != str(q["operation_id"]) {
		return connectionFailure(q)
	}
	if code == 0 {
		identity, _ := reply["owner"].(map[string]any)
		if str(identity["client"]) != str(q["client"]) || !hashPattern.MatchString(str(identity["store_id"])) || has(q, "owner") && str(identity["store_id"]) != str(q["owner"]) || has(q, "approval") && str(reply["approval"]) != str(q["approval"]) {
			return connectionFailure(q)
		}
	}
	return reply, code
}

var windowsAbsolute = regexp.MustCompile(`^(?:[A-Za-z]:[/\\]|\\\\\?\\[A-Za-z]:\\)`)

func sameRoot(requested, observed string) bool {
	// PurePath leaves ".." components intact. A string cleanup cannot prove
	// which directory a parent traversal denotes on the other host.
	if parentStep(requested) || parentStep(observed) {
		return false
	}
	if windowsAbsolute.MatchString(observed) {
		normalize := func(p string) string { return path.Clean(strings.ReplaceAll(p, `\`, "/")) }
		return windowsAbsolute.MatchString(requested) && strings.EqualFold(normalize(requested), normalize(observed))
	}
	return strings.HasPrefix(observed, "/") && !strings.HasPrefix(observed, "//") && strings.HasPrefix(requested, "/") && !strings.HasPrefix(requested, "//") && path.Clean(requested) == path.Clean(observed)
}
func parentStep(p string) bool {
	if windowsAbsolute.MatchString(p) {
		p = strings.ReplaceAll(p, `\`, "/")
	}
	return strings.Contains("/"+p+"/", "/../")
}
func printable(s string) bool {
	return s != "" && strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}
func diagnose(q object, expectedOwner string, via transport) (object, int) {
	checks := object{"ssh": "not_checked", "manager": "not_checked", "protocol": "not_checked", "store": "not_checked"}
	report := object{"schema_version": diagnostic, "destination": q["destination"], "client": q["client"], "requested_root": q["root"], "checks": checks, "goal_status": "blocked"}
	fail := func(stage, reason string) (object, int) {
		if stage != "" {
			checks[stage] = "failed"
		}
		report["error"] = reason
		return report, 1
	}
	if err := validate(q, false); err != nil {
		return fail("", "invalid_diagnostic_target")
	}
	if expectedOwner != "" && !hashPattern.MatchString(expectedOwner) {
		return fail("", "invalid_expected_store_id")
	}
	for _, probe := range []struct{ stage, command string }{{"ssh", "echo " + shellMarker}, {"manager", "ratel --version"}} {
		code, body, err := via(str(q["destination"]), probe.command, nil, 20*time.Second, probeLimit)
		if err != nil {
			switch {
			case errors.Is(err, exec.ErrNotFound), errors.Is(err, os.ErrNotExist):
				return fail(probe.stage, "ssh_client_unavailable")
			case errors.Is(err, context.DeadlineExceeded):
				return fail(probe.stage, "ssh_probe_timed_out")
			default:
				return fail(probe.stage, "ssh_probe_unverified")
			}
		}
		if code == 255 {
			return fail(probe.stage, "ssh_connection_unverified")
		}
		body = bytes.TrimSpace(body)
		if probe.stage == "ssh" {
			if code != 0 || string(body) != shellMarker {
				return fail(probe.stage, "remote_shell_unverified")
			}
		} else {
			if code != 0 {
				return fail(probe.stage, "remote_manager_not_runnable")
			}
			if !versionPattern.Match(body) {
				return fail(probe.stage, "remote_manager_version_unverified")
			}
			report["manager_version"] = string(body)
		}
		checks[probe.stage] = "ok"
	}
	reply, code := exchange(q, via, false)
	if str(reply["diagnostic"]) != diagnostic {
		if str(reply["error"]) == "remote_request_invalid" {
			return fail("protocol", "worker_diagnostic_unsupported")
		}
		return fail("protocol", "worker_response_unverified")
	}
	host := str(reply["execution_host"])
	if !printable(host) || utf8.RuneCountInString(host) > 255 || str(reply["manager_version"]) != str(report["manager_version"]) {
		return fail("protocol", "worker_identity_unverified")
	}
	report["execution_host"] = host
	report["protocol"] = protocol
	checks["protocol"] = "ok"
	if code != 0 {
		reason := str(reply["error"])
		if !oneOf(reason, "store_path_or_identity_file_missing", "store_access_denied") {
			reason = "store_identity_unverified"
		}
		return fail("store", reason)
	}
	identity, _ := reply["owner"].(map[string]any)
	if str(reply["goal_status"]) != "complete" || !printable(str(identity["root"])) || !sameRoot(str(q["root"]), str(identity["root"])) {
		return fail("store", "store_identity_unverified")
	}
	selected := object{}
	for _, k := range []string{"client", "root", "instance_id", "store_id", "agent_dir", "cindy_ssh_provider"} {
		if has(identity, k) {
			selected[k] = identity[k]
		}
	}
	report["owner"] = selected
	if expectedOwner != "" && expectedOwner != str(identity["store_id"]) {
		return fail("store", "store_identity_changed")
	}
	checks["store"] = "ok"
	report["goal_status"] = "complete"
	return report, 0
}

func progress(out io.Writer, start time.Time, stage, status string, operation any, reply object) {
	event := object{"schema_version": "larj.progress.v1", "event": "progress", "elapsed_seconds": float64(time.Since(start).Milliseconds()) / 1000, "stage": stage, "status": status, "operation_id": operation}
	if reply != nil {
		counts := object{}
		result, _ := reply["result"].(map[string]any)
		if prior, ok := result["counts"].(map[string]any); ok {
			for k, v := range prior {
				if _, ok := v.(json.Number); ok {
					counts[k] = v
				}
			}
		}
		for k, name := range map[string]string{"records": "record_count", "actions": "action_count"} {
			v := reflect.ValueOf(reply[k])
			if v.IsValid() && v.Kind() == reflect.Slice {
				counts[name] = v.Len()
			}
		}
		event["counts"] = counts
		event["goal_status"] = reply["goal_status"]
	}
	_ = json.NewEncoder(out).Encode(event)
}

func run(words []string, opts map[string][]string, via transport, stderr io.Writer) (object, int) {
	fail := func(reason string) (object, int) { return object{"goal_status": "blocked", "error": reason}, 1 }
	get := func(key string) string {
		v := opts[key]
		if len(v) == 0 {
			return ""
		}
		return v[len(v)-1]
	}
	if len(words) != 2 || words[0] != "remote" {
		return fail("remote_request_invalid")
	}
	verb := words[1]
	host := get("ssh_host")
	executor := get("cindy_executor_only") == "true"
	if host == localOwner {
		return fail("remote_ssh_alias_invalid")
	}
	if get("local") == "true" {
		host = localOwner
	} else if executor {
		host = "local-executor"
	}
	q := object{"protocol": protocol, "verb": verb, "client": get("client"), "root": get("root"), "destination": host}
	if get("pi_agent_dir") != "" {
		q["pi_agent_dir"] = get("pi_agent_dir")
	}
	if !oneOf(verb, "records", "doctor") {
		q["owner"] = get("owner")
	}
	if verb == "plan" {
		if len(opts["record_id"]) > 1 {
			members := slices.Clone(opts["record_id"])
			slices.Sort(members)
			q["record_ids"] = members
		} else {
			q["record_id"] = get("record_id")
		}
		q["frontend_only"] = get("frontend_only") == "true"
		for _, k := range []string{"bindings", "codex_bin"} {
			q[k] = nil
			if len(opts[k]) > 0 {
				q[k] = get(k)
			}
		}
		if get("provider_only") == "true" {
			q["provider_only"] = true
		}
	}
	if oneOf(verb, "apply", "status", "verify") {
		q["operation_id"] = get("operation_id")
		q["approval"] = get("approval")
	}
	if verb == "apply" {
		q["clients_closed"] = get("clients_closed") == "true"
	}
	// These modes require local proof of a second physical controller or an
	// executor-only registration. Never silently drop an unverified selector.
	client := str(q["client"])
	cindy := client == "native" && verb == "plan" && get("cindy_task") != ""
	if cindy {
		q["cindy_task"] = get("cindy_task")
	}
	joint := cindy || verb == "plan" && oneOf(client, "t3code", "paseo", "orca") && str(q["codex_bin"]) != "" && q["provider_only"] != true ||
		strings.HasPrefix(str(q["operation_id"]), "joint-") && oneOf(client, "t3code", "paseo", "orca") ||
		verb == "apply" && get("controller_plan") != "" && client == "native"
	if executor || get("controller_plan") != "" && (!joint || !oneOf(client, "native", "orca")) || get("cindy_task") != "" && !cindy || get("cindy_db") != "" || get("cindy_host_profile") != "" || get("cindy_controller_profile") != "" || get("cindy_controller_device") != "" {
		return fail("remote_controller_binding_unavailable")
	}
	stage := verb
	if stage == "records" {
		stage = "inventory"
	}
	start := time.Now()
	if get("progress") == "true" {
		progress(stderr, start, stage, "started", q["operation_id"], nil)
	}
	var result object
	var code int
	if verb == "doctor" {
		result, code = diagnose(q, get("owner"), via)
	} else if joint {
		q["offline_joint"] = jointGuard
		result, code = jointExchange(q, via, get("controller_plan"))
	} else if q["client"] == "native" {
		result, code = nativeExchange(q, via)
	} else if oneOf(str(q["client"]), "t3code", "paseo") {
		result, code = daemonExchange(q, via)
	} else {
		result, code = exchange(q, via, false)
	}
	if get("progress") == "true" {
		status := "completed"
		if code != 0 {
			status = "failed"
		}
		progress(stderr, start, stage, status, result["operation_id"], result)
	}
	return result, code
}

// Run executes a parsed public remote command. Returned codes are the remote
// operation's own exit status or a local protocol/transport failure.
func Run(words []string, opts map[string][]string) (any, int) {
	return run(words, opts, ssh, os.Stderr)
}
