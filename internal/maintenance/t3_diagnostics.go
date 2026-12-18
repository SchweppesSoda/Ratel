package maintenance

import (
	"bytes"
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

var t3Trace = regexp.MustCompile("^userdata/logs/(server|desktop)\\.trace\\.ndjson(\\.[1-9][0-9]*)?$")
var t3Renderer = regexp.MustCompile("^userdata/logs/renderer-history\\.ndjson(\\.[1-9][0-9]*)?$")
var traceID = regexp.MustCompile("^[0-9a-f]{32}$")
var spanID = regexp.MustCompile("^[0-9a-f]{16}$")
var nanoTime = regexp.MustCompile("^[0-9]{1,24}$")

func t3Sink(path string) string {
	switch {
	case t3Trace.MatchString(path):
		return "trace"
	case t3Renderer.MatchString(path):
		return "renderer"
	case path == "userdata/logs/event-loop-stalls.ndjson":
		return "stalls"
	case path == "userdata/logs/relay-client.ndjson", path == "userdata/logs/server-child.log":
		return "service"
	}
	return ""
}

func t3Number(raw any) bool {
	n, ok := raw.(json.Number)
	if !ok {
		return false
	}
	if !strings.ContainsAny(n.String(), ".eE") {
		if n == "-0" {
			return true
		}
		_, err := strconv.ParseUint(n.String(), 10, 64)
		return err == nil
	}
	v, err := n.Float64()
	return err == nil && v >= 0 && !math.IsInf(v, 0)
}

func t3Fields(row object, required, optional string) bool {
	for _, key := range strings.Fields(required) {
		if _, ok := row[key]; !ok {
			return false
		}
	}
	return fields(row, strings.Fields(required+" "+optional))
}

func t3Row(kind string, row object) bool {
	switch kind {
	case "trace":
		if !t3Fields(row, "type kind name traceId spanId startTimeUnixNano endTimeUnixNano sampled attributes events links", "parentSpanId durationMs exit scope resourceAttributes status") {
			return false
		}
		if !contains([]string{"internal", "server", "client", "producer", "consumer"}, value(row["kind"])) {
			return false
		}
		_, name := row["name"].(string)
		_, sampled := row["sampled"].(bool)
		_, attrs := row["attributes"].(object)
		_, events := row["events"].([]any)
		_, links := row["links"].([]any)
		if !name || !sampled || !attrs || !events || !links || !traceID.MatchString(value(row["traceId"])) || !spanID.MatchString(value(row["spanId"])) || !nanoTime.MatchString(value(row["startTimeUnixNano"])) || !nanoTime.MatchString(value(row["endTimeUnixNano"])) {
			return false
		}
		switch row["type"] {
		case "effect-span":
			_, ok := row["exit"].(object)
			return ok
		case "otlp-span":
			for _, k := range []string{"scope", "resourceAttributes", "status"} {
				if _, ok := row[k].(object); !ok {
					return false
				}
			}
			return true
		}
	case "renderer":
		if !t3Fields(row, "version mainPid mainSessionStartedAtUnixMs timestampUnixMs event webContentsId surface rendererPid rendererPidSource rendererCreationTimeMs memory", "tabId") {
			return false
		}
		version, ok := row["version"].(json.Number)
		if !ok {
			return false
		}
		v, err := version.Float64()
		if err != nil || v != 1 || !contains([]string{"created", "destroyed", "dom-ready", "sample", "identified"}, value(row["event"])) || !contains([]string{"main", "preview"}, value(row["surface"])) || !contains([]string{"current", "last-known", "unavailable"}, value(row["rendererPidSource"])) {
			return false
		}
		for _, k := range []string{"mainPid", "mainSessionStartedAtUnixMs", "timestampUnixMs", "webContentsId"} {
			if !t3Number(row[k]) {
				return false
			}
		}
		for _, k := range []string{"rendererPid", "rendererCreationTimeMs"} {
			if row[k] != nil && !t3Number(row[k]) {
				return false
			}
		}
		if _, ok := row["tabId"].(string); row["tabId"] != nil && !ok {
			return false
		}
		if row["memory"] == nil {
			return true
		}
		mem, ok := row["memory"].(object)
		if !ok || !t3Fields(mem, "kind sampledAtUnixMs workingSetBytes peakWorkingSetBytes", "") {
			return false
		}
		if _, ok := mem["kind"].(string); !ok {
			return false
		}
		return t3Number(mem["sampledAtUnixMs"]) && t3Number(mem["workingSetBytes"]) && t3Number(mem["peakWorkingSetBytes"])
	case "stalls":
		if !t3Fields(row, "time delayMaxMs utilization cpuUserMs cpuSystemMs majorPageFaults minorPageFaults involuntaryContextSwitches rssMb", "") {
			return false
		}
		for k, n := range row {
			if k != "time" && !t3Number(n) {
				return false
			}
		}
		_, ok := row["time"].(string)
		return ok
	case "service":
		if !t3Fields(row, "message level timestamp annotations spans fiberId", "") || !contains([]string{"TRACE", "DEBUG", "INFO", "WARN", "ERROR", "FATAL"}, value(row["level"])) {
			return false
		}
		_, message := row["message"].(string)
		_, messages := row["message"].([]any)
		_, stamp := row["timestamp"].(string)
		_, annotations := row["annotations"].(object)
		_, spans := row["spans"].(object)
		_, fiber := row["fiberId"].(string)
		return (message || messages) && stamp && annotations && spans && fiber
	}
	return false
}

// Qualify every line of the pinned file. A provider payload sharing a sink
// with valid diagnostics disqualifies the entire file.
func (r *review) t3Diagnostic(rel, kind string) {
	const limit = 16 << 20
	proof, body, err := fileProof(r.p.root, rel, limit, limit)
	if err != nil {
		r.add(rel, "logs", "unqualified", reasonFor(err, "diagnostic"))
		return
	}
	if r.proofs != nil {
		r.proofs.files[rel] = proof
	}
	if len(body) != 0 && proof["mtime_ns"].(int64) < r.cutoff {
		body = bytes.ReplaceAll(body, []byte("\r\n"), []byte("\n"))
		body = bytes.ReplaceAll(body, []byte("\r"), []byte("\n"))
		valid := true
		for line := range bytes.SplitSeq(bytes.TrimSuffix(body, []byte("\n")), []byte("\n")) {
			if len(line) == 0 {
				valid = false
				break
			}
			v, err := hostfs.DecodeJSON(line)
			if err != nil {
				r.add(rel, "logs", "unqualified", reasonFor(err, "diagnostic"))
				return
			}
			row, ok := v.(object)
			if !ok || !t3Row(kind, row) {
				valid = false
				break
			}
		}
		if valid {
			r.add(rel, "logs", "eligible_for_plan", "closed_t3_diagnostic_sink_past_explicit_retention")
			return
		}
	}
	r.add(rel, "logs", "retain", "recent_or_unverified_t3_diagnostic")
}
