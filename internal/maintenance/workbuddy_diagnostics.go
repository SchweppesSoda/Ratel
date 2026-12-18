package maintenance

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

const wbDay = `\d{4}-\d{2}-\d{2}`
const wbStamp = wbDay + `T[0-9:.]+(?:Z|[+-]\d{2}:\d{2})`
const wbRootStamp = wbDay + `T[0-9:.+Z-]+`
const wbQualified = "qualified_workbuddy_nested_diagnostic"
const wbUnverified = "workbuddy_diagnostic_format_unverified"

var wbDirectory = regexp.MustCompile(`^logs/(?:` + wbDay + `(?:/sdk(?:/conversations)?)?|migration|update|database|editor_sdk|perf|Crash-Log|weixinpay|startup(?:/` + wbDay + `)?|sandbox(?:/\d{8})?)$`)
var wbDated = regexp.MustCompile(`^logs/` + wbDay + `$`)
var wbDate = regexp.MustCompile(wbDay + `|\d{8}`)
var wbWorkspace = regexp.MustCompile(`^[A-Za-z0-9_-]+__[0-9a-f]{32}\.log$`)
var wbWorkspaceLine = regexp.MustCompile(`^\[\d{4}/\d{1,2}/\d{1,2} [0-9:.]+\] \[(?:Info|Warn|Warning|Error|Debug)\] \[`)
var wbRootLogs = map[string]*regexp.Regexp{
	"main.log": nil, "daemon.log": nil, "renderer.log": nil, "file-service.log": nil, "network-failover.jsonl": nil,
	"AppStartup.log":                 regexp.MustCompile("^" + wbRootStamp + ` \[AppStartup\] appName=WorkBuddy `),
	"automation.log":                 regexp.MustCompile("^" + wbRootStamp + ` \[(?:INFO|WARN|ERROR)\] \[LocalAutomationScheduler\] `),
	"installer.log":                  regexp.MustCompile(`^\[install-\d+\] (?:INFO|WARN|ERROR) `),
	"mcp-apps-diag.log":              regexp.MustCompile(`^\[` + wbRootStamp + `\] \[pid=\d+\] `),
	"register.log":                   regexp.MustCompile("^" + wbRootStamp + ` === register start ===`),
	"vendor-extract.log":             regexp.MustCompile("^" + wbRootStamp + ` \[(?:INFO|WARN|ERROR)\] ensureAll `),
	"win-share-target-registrar.log": regexp.MustCompile("^" + wbRootStamp + ` self-heal start msix=`),
}
var wbDateLogs = map[string]*regexp.Regexp{
	"edge-sync.log":                regexp.MustCompile(`^T[0-9:.]+Z\] \[pid=\d+\] `),
	"daemon-memory-diag.log":       regexp.MustCompile(`^T[0-9:.]+Z\] rss=[0-9.]+MB heap=`),
	"extension-scheduler-diag.log": regexp.MustCompile(`^T[0-9:.]+Z\] \[ext=[A-Za-z0-9_-]+\] `),
}

func wbStrings(obj object, names ...string) bool {
	for _, key := range names {
		if _, ok := obj[key].(string); !ok {
			return false
		}
	}
	return true
}

func (r *review) wbHeader(rel string) (bool, error) {
	raw, err := r.readPrefix(rel, byteBudget, 64<<10)
	if err != nil {
		return false, err
	}
	name, dir := path.Base(rel), path.Dir(rel)
	first, tail, _ := bytes.Cut(raw, []byte{'\n'})
	first = bytes.TrimSuffix(first, []byte{'\r'})
	if wbDated.MatchString(dir) {
		if wbWorkspace.MatchString(name) {
			return bytes.HasPrefix(first, []byte("Workspace Path: ")) && wbWorkspaceLine.Match(tail), nil
		}
		pattern := wbDateLogs[name]
		rest, ok := bytes.CutPrefix(first, []byte("["+path.Base(dir)))
		return ok && pattern != nil && pattern.Match(rest), nil
	}
	pattern, known := wbRootLogs[name]
	if !known {
		return genericLog.Match(first), nil
	}
	if pattern != nil {
		return pattern.Match(first), nil
	}
	v, err := hostfs.DecodeJSON(first)
	if err != nil {
		return false, err
	}
	row, _ := v.(object)
	switch name {
	case "file-service.log":
		return wbStrings(row, "time", "event", "filePath"), nil
	case "network-failover.jsonl":
		_, ok := integer(row["pid"])
		return row["kind"] == "audit" && ok && wbStrings(row, "ts", "operation", "operationId"), nil
	default:
		_, ok := row["message"].([]any)
		return ok && wbStrings(row, "timestamp", "level", "scope") && contains([]string{"debug", "info", "warn", "error"}, value(row["level"])), nil
	}
}

func (r *review) wbOldStamp(stamp string) bool {
	t, err := time.Parse(time.RFC3339Nano, stamp)
	return err == nil && t.Before(time.Unix(0, r.cutoff))
}

func (r *review) wbOldDates(rel string) (bool, error) {
	for _, at := range wbDate.FindAllStringIndex(rel, -1) {
		digit := func(i int) bool { return i >= 0 && i < len(rel) && rel[i] >= '0' && rel[i] <= '9' }
		if digit(at[0]-1) || digit(at[1]) {
			continue
		}
		layout := "20060102"
		if at[1]-at[0] == 10 {
			layout = "2006-01-02"
		}
		t, err := time.Parse(layout, rel[at[0]:at[1]])
		if err != nil || t.Year() == 0 {
			return false, errValue
		}
		if !t.Before(time.Unix(0, r.cutoff)) {
			return false, nil
		}
	}
	return true, nil
}

var wbSDKLog = regexp.MustCompile(`^logs/` + wbDay + `/sdk/conversations/(operation|__cloud__|[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})\.log$`)
var wbSDKLine = regexp.MustCompile(`^(` + wbStamp + `) (.+?) (\{.*\})$`)
var wbSDKKeys = strings.Fields(`url total count ids requested returned filter page size transport view space kind
conversationOrigin state instanceId restoredOrphanPending byteLength itemCount hasOlder headIds states
trigger from decision reason ownerKinds conflicts truncated items resultScope blockCount mode modelId
queueOwner isBusyForQueue dispatching queueSizeBefore input valid to actions queueReserved status cwd
conversationId reconnecting generation sessionId streaming connectionId launchSpecMs httpReadyMs
connectMs emitted cached replaying totalTokens contextWindow hasByCategory byCategoryVersion line
latestRequestState dispatchGeneration optionMode requestedInteractionMode requestedRuntimePermissionMode
configManagerMode requestId output completeAssistantStream hasUsage hasTitle resourceEffectCount blocks
type missing stateEvent messageId event stopReason hasFatalError hasTurnError requestState
errorMessageMetaType queueSize finalState previous completed previousFingerprint nextFingerprint changed
envChangedKeys method route durationMs errorKind httpStatus level createdBy isBackgroundAutomation
projectScope projectTaskView ms`)
var wbOperationActions = strings.Fields("list create get create:ready delete")
var wbCloudActions = []string{"fetchList", "listByIds"}
var wbConversationActions = []string{
	"lifecycle:created", "method:requests", "method:requests:result", "busy-ownership:reconcile",
	"artifact:query-started", "artifact:query-completed", "method:sendPrompt",
	"[QueueDiag] core.sendPrompt.direct", "[QueueDiag] prepareQueueDrain.skip",
	"state-machine:transition", "runtime-status:persisted", "connection:create",
	"runtime:session-load-fresh", "connection:state", "usage:session-scope", "dispatch:mode-resolved",
	"event-machine:dispatch", "ensureRuntime", "runtime.applyStopReason", "connection:runtime-refreshed",
	"cloud.http.detail.request_started", "cloud.http.detail.request_completed",
	"cloud.http.detail.request_failed", "lifecycle:dispose",
	"LOCAL_HTTP_CONNECTION >> acquire local http runtime", "LOCAL_HTTP_CONNECTION >> sse connected",
	"LOCAL_HTTP_CONNECTION >> connected", "LOCAL_HTTP_CONNECTION >> highfreq",
	"LOCAL_HTTP_CONNECTION >> session/prompt blocks", "LOCAL_HTTP_CONNECTION >> runtime refresh requires worker restart",
	"LOCAL_HTTP_CONNECTION >> killWorker", "LOCAL_HTTP_CONNECTION >> disconnect",
}

func wbBlocks(raw any) bool {
	blocks, ok := raw.([]any)
	if !ok {
		return false
	}
	for _, item := range blocks {
		block, _ := item.(object)
		missing, ok := block["missing"].([]any)
		if !ok || len(block) != 2 || !contains([]string{"text", "image", "resource_link"}, value(block["type"])) {
			return false
		}
		for _, key := range missing {
			if !contains([]string{"data", "mimeType", "name", "uri"}, value(key)) {
				return false
			}
		}
	}
	return true
}

// An encoded transport line can itself contain nested metadata. Check it at
// the same depth budget as ordinary fields, including any further wrappers.
func wbSDKMetadata(raw any, depth int) bool {
	if depth > 8 {
		return false
	}
	switch v := raw.(type) {
	case object:
		if !fields(v, wbSDKKeys) {
			return false
		}
		for k, item := range v {
			if !wbSDKMetadata(item, depth+1) {
				return false
			}
			switch k {
			case "line":
				line, ok := strings.CutPrefix(value(item), "[LocalHttpConnection] request ok ")
				if !ok || !strings.HasPrefix(line, "{") || !strings.HasSuffix(line, "}") {
					return false
				}
				encoded, err := hostfs.DecodeJSON([]byte(line))
				if err != nil || !wbSDKMetadata(encoded, depth+1) {
					return false
				}
			case "blocks":
				if !wbBlocks(item) {
					return false
				}
			}
		}
	case []any:
		if len(v) > 2000 {
			return false
		}
		for _, x := range v {
			if !wbSDKMetadata(x, depth+1) {
				return false
			}
		}
	case string:
		return utf8.RuneCountInString(v) <= 4096
	case nil, bool, json.Number:
	default:
		return false
	}
	return true
}

func (r *review) wbSDK(name, line string) bool {
	m := wbSDKLine.FindStringSubmatch(line)
	if m == nil || !r.wbOldStamp(m[1]) {
		return false
	}
	operation, cloud := contains(wbOperationActions, m[2]), contains(wbCloudActions, m[2])
	if name == "operation" && !operation || name == "__cloud__" && !cloud || !operation && !cloud && !contains(wbConversationActions, m[2]) {
		return false
	}
	row, err := hostfs.DecodeJSON([]byte(m[3]))
	return err == nil && wbSDKMetadata(row, 0)
}

var wbMarkLine = regexp.MustCompile(`^\[(` + wbStamp + `)\] (\{.*\})$`)
var wbMarkKeys = strings.Fields("_type timestamp epochMs phase source pid proc timeOrigin data elapsed delta flowType totalDurationMs totalMarks phases")

func wbPayload(raw any) bool {
	switch v := raw.(type) {
	case object:
		for k, item := range v {
			switch k {
			case "content", "messages", "prompt", "contentBlocks", "toolResult", "text", "image":
				return true
			}
			if wbPayload(item) {
				return true
			}
		}
	case []any:
		for _, item := range v {
			if wbPayload(item) {
				return true
			}
		}
	}
	return false
}

func (r *review) wbMark(line string) bool {
	m := wbMarkLine.FindStringSubmatch(line)
	if m == nil || !r.wbOldStamp(m[1]) {
		return false
	}
	raw, err := hostfs.DecodeJSON([]byte(m[2]))
	row, _ := raw.(object)
	if err != nil || !fields(row, wbMarkKeys) || wbPayload(row) {
		return false
	}
	switch row["_type"] {
	case "mark":
		return wbStrings(row, "phase", "source", "proc")
	case "summary":
		return row["flowType"] == "startup" || row["flowType"] == "worker-startup"
	}
	return false
}

func wbXlog(raw []byte) bool {
	// Mars LogCrypt frames have a 73-byte header and a zero trailer.
	if len(raw) == 0 {
		return false
	}
	for len(raw) > 0 {
		if len(raw) < 74 || raw[0] < 6 || raw[0] > 13 || raw[3] > 23 || raw[4] > 23 {
			return false
		}
		end := 73 + int64(binary.LittleEndian.Uint32(raw[5:9]))
		if end >= int64(len(raw)) || raw[end] != 0 {
			return false
		}
		raw = raw[end+1:]
	}
	return true
}

var wbLogger = regexp.MustCompile(`^logs/(migration|update|database)/(migration|update|database)-\d{8}\.log$`)
var wbSession = regexp.MustCompile(`Session started at (` + wbStamp + `)`)
var wbUninstall = regexp.MustCompile(`^\[` + wbDay + `T[0-9:]+\] \[QmProtector\] `)
var wbANSI = regexp.MustCompile(`\x1b\[[0-9;]*m`)
var wbEditor = regexp.MustCompile(`^` + wbDay + ` [0-9:.]+ \[\d+\] [IWEFD]/(?:SDK|editor_sdk):`)
var wbStartup = regexp.MustCompile(`^logs/startup/startup-` + wbDay + `\.log$`)
var wbBootstrap = regexp.MustCompile(`^\[` + wbStamp + `\] \[bootstrap \+\d+ms\] bootstrapMainProcess entered`)
var wbProcess = regexp.MustCompile(`^logs/startup/` + wbDay + `/\d+-\d{6}\.log$`)
var wbProcessLine = regexp.MustCompile(`^\[` + wbStamp + `\] \[\+\d+ms\] === Process started === pid=\d+ argv=`)
var wbMarks = regexp.MustCompile(`^logs/(?:startup/` + wbDay + `/\d+-\d{6}|perf/worker-startup-\d{8}-\d{6})\.jsonl$`)
var wbSandbox = regexp.MustCompile(`^logs/sandbox/\d{8}/sandbox_(?:center|gc)_\d+_\d{3}\.log$`)
var wbSandboxLine = regexp.MustCompile(`^\[\d{4}/\d{2}/\d{2} [0-9:.]+\]\[\d+\]\[sandbox-(?:center|gc|core)\]\[[IWEFD]\] `)
var wbMapping = regexp.MustCompile(`^logs/sandbox/\d{8}/sandbox_(?:center|gc)_\d+\.mmap3$`)
var wbPayment = regexp.MustCompile(`^logs/weixinpay/weixinpay_\d{8}\.(xlog|seq)$`)
var wbCounter = regexp.MustCompile(`^\d{1,10}$`)

const wbPIDs = "logs/perf-metrics-cli-pids.json"

func (r *review) wbText(rel string, raw []byte) bool {
	if !utf8.Valid(raw) {
		return false
	}
	body := strings.ReplaceAll(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\r", "\n")
	first, _, _ := strings.Cut(strings.TrimLeft(body, "\n"), "\n")
	if first == "" {
		return false
	}
	logger := wbLogger.FindStringSubmatch(rel)
	sdk := wbSDKLog.FindStringSubmatch(rel)
	var valid func(string) bool
	switch {
	case logger != nil:
		dates := wbSession.FindAllStringSubmatch(body, -1)
		if logger[1] != logger[2] || first != strings.Repeat("=", 80) || len(dates) == 0 ||
			!strings.Contains(body, "Logger initialized at ") || !strings.Contains(body, strings.ReplaceAll(rel, "/", "\\")) {
			return false
		}
		for _, date := range dates {
			if !r.wbOldStamp(date[1]) {
				return false
			}
		}
		return logger[1] != "migration" || strings.Contains(body, "=== Migration Completed ===") && strings.Contains(body, "Status: SUCCESS")
	case wbStartup.MatchString(rel):
		return wbBootstrap.MatchString(first)
	case wbProcess.MatchString(rel):
		return wbProcessLine.MatchString(first)
	case sdk != nil:
		valid = func(line string) bool { return r.wbSDK(sdk[1], line) }
	case wbMarks.MatchString(rel):
		valid = r.wbMark
	case rel == "logs/update/qm-uninstall.log":
		valid = wbUninstall.MatchString
	case rel == "logs/editor_sdk/editor_sdk.log":
		valid = func(line string) bool { return line == "" || wbEditor.MatchString(wbANSI.ReplaceAllString(line, "")) }
	case wbSandbox.MatchString(rel):
		valid = func(line string) bool { return line == "" || wbSandboxLine.MatchString(line) }
	default:
		return false
	}
	for line := range strings.SplitSeq(strings.TrimSuffix(body, "\n"), "\n") {
		if !valid(line) {
			return false
		}
	}
	return true
}

func (r *review) wbDiagnostic(rel string) (string, error) {
	raw, err := r.read(rel, smallBudget)
	if err != nil {
		return "", err
	}
	if !r.aged(rel) {
		return "recent_workbuddy_diagnostic", nil
	}
	old, err := r.wbOldDates(rel)
	if err != nil {
		return "", err
	}
	if !old {
		return "recent_workbuddy_diagnostic", nil
	}
	valid := false
	switch {
	case rel == wbCursor:
		return "crash_processing_cursor", nil
	case wbReport.MatchString(rel):
		return r.wbCrashReport(rel, raw)
	case wbMapping.MatchString(rel):
		valid = len(raw) == 150*1024 && bytes.Count(raw, []byte{0}) == len(raw)
	case wbPayment.MatchString(rel):
		if strings.HasSuffix(rel, ".seq") {
			pair := strings.TrimSuffix(rel, ".seq") + ".xlog"
			paired, e := r.read(pair, smallBudget)
			if e != nil {
				return "", e
			}
			valid = wbCounter.Match(raw) && wbXlog(paired)
			if valid && r.proofs != nil {
				r.proofs.deps[rel] = []string{pair}
			}
		} else {
			valid = wbXlog(raw)
		}
	case rel == wbPIDs:
		v, e := hostfs.DecodeJSON(raw)
		if e != nil {
			return "", e
		}
		row, _ := v.(object)
		captured, n := integer(row["capturedAtMs"])
		pids, p := row["pids"].([]any)
		valid = len(row) == 2 && n && captured < r.cutoff/1e6 && p && len(pids) == 0
	default:
		valid = r.wbText(rel, raw)
	}
	if valid {
		return wbQualified, nil
	}
	return wbUnverified, nil
}

func (r *review) wbObservation(rel string) {
	reason, err := r.wbDiagnostic(rel)
	decision := "retain"
	if err != nil {
		decision, reason = "unqualified", reasonFor(err, "diagnostic")
	} else if reason == wbQualified {
		decision = "eligible_for_plan"
	} else if reason == wbUnverified {
		decision = "unqualified"
	}
	r.add(rel, "logs", decision, reason)
}
