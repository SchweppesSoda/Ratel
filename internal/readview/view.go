// Package readview writes the public streams for read-only record commands.
package readview

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type doc = map[string]any

func field(m doc, keys ...string) any {
	for _, k := range keys {
		if x := m[k]; x != nil && x != "" {
			return x
		}
	}
	return nil
}
func str(x any) string {
	switch v := x.(type) {
	case nil:
		return ""
	case bool:
		if v {
			return "True"
		}
		return "False"
	case string:
		return v
	default:
		return fmt.Sprint(v)
	}
}
func label(m doc, fallback string, keys ...string) string {
	if v := field(m, keys...); v != nil {
		return str(v)
	}
	return fallback
}
func obj(v any) doc    { m, _ := v.(map[string]any); return m }
func list(v any) []any { a, _ := v.([]any); return a }
func rows(v any) []doc {
	if typed, ok := v.([]doc); ok {
		return typed
	}
	out := []doc{}
	for _, x := range list(v) {
		if d := obj(x); d != nil {
			out = append(out, d)
		}
	}
	return out
}
func number(v any) int { n, _ := strconv.Atoi(str(v)); return n }
func yes(v any) string {
	if v == true {
		return "yes"
	}
	return "no"
}
func last(o map[string][]string, k string) string {
	v := o[k]
	if len(v) == 0 {
		return ""
	}
	return v[len(v)-1]
}
func limitOf(o map[string][]string) int {
	v := last(o, "limit")
	if v == "" {
		return 20
	}
	n, e := strconv.Atoi(v)
	if e != nil || n < 0 {
		return 20
	}
	return n
}
func visible(a []doc, n int) ([]doc, int) {
	if n == 0 || len(a) <= n {
		return a, 0
	}
	return a[:n], len(a) - n
}
func normalized(raw any) (doc, error) {
	b, e := json.Marshal(raw)
	if e != nil {
		return nil, e
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var d doc
	e = dec.Decode(&d)
	return d, e
}

type Progress struct {
	start  time.Time
	stderr io.Writer
	stage  string
}

func lineEnd() string {
	if runtime.GOOS == "windows" {
		return "\r\n"
	}
	return "\n"
}

func Start(command string, o map[string][]string, errOut io.Writer) *Progress {
	if command != "records" || last(o, "progress") != "true" || last(o, "client") == "antigravity" || last(o, "include_titles") == "true" && last(o, "client") != "t3code" {
		return nil
	}
	p := &Progress{time.Now(), errOut, "inventory"}
	p.emit("started", nil)
	return p
}

// Native operations return directly from the dispatcher, before Finish.
func NativeProgress(words []string, o map[string][]string, errOut io.Writer) *Progress {
	if last(o, "progress") != "true" {
		return nil
	}
	id := last(o, "operation_id")
	if last(o, "client") != "native" && !strings.HasPrefix(id, "native-") && !strings.HasPrefix(id, "joint-native-") {
		return nil
	}
	stage := ""
	switch words[0] {
	case "delete":
		stage = last(o, "delete_action")
	case "operation":
		if len(words) == 2 {
			stage = words[1]
		}
	}
	if stage == "" {
		return nil
	}
	p := &Progress{time.Now(), errOut, stage}
	p.emit("started", map[string]int{"selected_count": len(o["record_id"])})
	return p
}

func (p *Progress) EndOperation(value any, code int) {
	if p == nil {
		return
	}
	result, _ := value.(doc)
	status := "failed"
	if code == 0 {
		status = "completed"
	}
	counts := obj(result["counts"])
	p.emit(status, map[string]int{"batch_count": number(counts["batch_count"]), "action_count": number(counts["action_count"]), "blocker_count": len(rows(result["blockers"]))})
}
func (p *Progress) emit(status string, counts map[string]int) {
	if p == nil || p.stderr == nil {
		return
	}
	d := doc{"schema_version": "larj.progress.v1", "event": "progress", "stage": p.stage, "status": status, "elapsed_seconds": math.Round(time.Since(p.start).Seconds()*1000) / 1000}
	if counts != nil {
		d["counts"] = counts
	}
	raw, e := json.Marshal(d)
	if e == nil {
		_, e = io.WriteString(p.stderr, string(raw)+lineEnd())
	}
	if e != nil {
		p.stderr = nil
	}
}

const countOption = "_ratel_readview_counts"

func CaptureProjects[T any](o map[string][]string, items []T, errors int, projectID func(T) string) {
	if last(o, "progress") != "true" {
		return
	}
	projects := map[string]bool{}
	for _, item := range items {
		if id := projectID(item); id != "" {
			projects[id] = true
		}
	}
	CaptureClient(o, len(items), len(projects), errors)
}

// CaptureClient is called immediately before returning a completed inventory,
// after selectors and reader options have been validated. No key enters a plan.
func CaptureClient(o map[string][]string, targets, projects, errs int) {
	if last(o, "progress") == "true" {
		o[countOption] = []string{strconv.Itoa(targets), strconv.Itoa(projects), strconv.Itoa(errs)}
	}
}

func (p *Progress) finish(o map[string][]string, d doc) {
	captured := o[countOption]
	delete(o, countOption)
	if d["error"] != nil {
		p.emit("failed", nil)
		return
	}
	if last(o, "client") != "" {
		if _, ok := d["count"]; !ok {
			p.emit("failed", nil)
			return
		}
		c := map[string]int{"selected_count": len(rows(d["targets"])), "error_count": len(rows(d["errors"]))}
		if len(captured) == 3 {
			c["target_count"] = number(captured[0])
			c["project_count"] = number(captured[1])
			c["error_count"] = number(captured[2])
		} else if len(o["project"])+len(o["record_id"])+len(o["thread_id"])+len(o["engine"])+len(o["all_projects"]) == 0 {
			c["target_count"] = len(rows(d["targets"]))
			c["project_count"] = len(rows(d["projects"]))
		}
		p.emit("completed", c)
		return
	}
	if _, ok := d["records"]; !ok {
		p.emit("failed", nil)
		return
	}
	p.emit("completed", map[string]int{"record_count": len(rows(d["records"])), "unmapped_frontend_count": len(rows(d["unmapped_frontend_sessions"])), "pi_count": number(d["pi_count"]), "claude_count": number(d["claude_count"])})
}

func Finish(command string, o map[string][]string, result any, code int, out, errOut io.Writer, p *Progress) (bool, error) {
	if command != "records" && command != "scan" {
		return false, nil
	}
	isJSON := last(o, "json") == "true"
	if isJSON && p == nil {
		return false, nil
	}
	d, e := normalized(result)
	if e != nil {
		return false, e
	}
	if p != nil {
		p.finish(o, d)
	}
	if isJSON {
		return false, nil
	}
	w := &streams{out: out, diag: errOut}
	if d["error"] != nil {
		w.failure(command, d, o)
		return true, w.err
	}
	if command == "scan" {
		w.scan(d, limitOf(o))
		return true, w.err
	}
	client := last(o, "client")
	if client == "antigravity" {
		if d["client"] == "antigravity" && d["counts"] != nil {
			w.print("Antigravity CLI: %d records\n", number(obj(d["counts"])["record_count"]))
			for _, r := range rows(d["records"]) {
				w.print("  %s  parent=%s\n    %s\n", single(str(r["record_id"]), 0), single(label(r, "-", "parent_record_id"), 0), display(r["native_root"], 240))
			}
		} else {
			w.print("Operation %s: %s\n", display(label(d, "-", "operation_id"), 160), display(label(d, "unknown", "goal_status", "status"), 160))
			if sc := obj(d["scope"]); sc != nil {
				w.print("  Client: %s, project: -, engine: all engines\n", display(label(sc, "-", "client"), 160))
			}
			w.blockers(d)
		}
		return true, w.err
	}
	if client != "" {
		w.client(client, d, limitOf(o))
		return true, w.err
	}
	if _, ok := d["records"]; !ok {
		w.blockers(d)
		return true, w.err
	}
	platforms := o["platform"]
	if !(len(platforms) == 1 && (platforms[0] == "pi" || platforms[0] == "claude")) {
		w.nativeRecords(d, limitOf(o))
	}
	for _, engine := range []string{"pi", "claude"} {
		if _, ok := d[engine+"_sessions"]; ok {
			w.sessions(engine, d, limitOf(o))
		}
	}
	return true, w.err
}

type streams struct {
	out, diag io.Writer
	err       error
}

func (s *streams) print(f string, v ...any) {
	if s.err == nil {
		_, s.err = fmt.Fprintf(s.out, strings.ReplaceAll(f, "\n", lineEnd()), v...)
	}
}
func (s *streams) diagnostic(f string, v ...any) {
	if s.err == nil {
		_, s.err = fmt.Fprintf(s.diag, strings.ReplaceAll(f, "\n", lineEnd()), v...)
	}
}
func (s *streams) blockers(d doc) {
	for _, b := range rows(d["blockers"]) {
		s.diagnostic("  Blocker: %s %s\n", display(label(b, "unknown", "blocker_code"), 160), human(label(b, "", "message", "remediation")))
	}
}
func (s *streams) client(client string, d doc, n int) {
	if _, exists := d["count"]; !exists {
		bs := rows(d["blockers"])
		if len(bs) > 0 {
			s.diagnostic("Error: %s\n", human(label(bs[0], "unknown", "message", "blocker_code")))
		}
		return
	}
	targets := rows(d["targets"])
	client = label(d, client, "client")
	s.print("Client %s: %d targets, %d project/engine/store groups\n", single(client, 160), len(targets), len(rows(d["groups"])))
	if report := obj(d["frontend_protection"]); report != nil {
		s.print("Independent protection %s (%s). Read-only evidence, no deletion authority.\n", single(str(report["status"]), 100), single(label(report, "unknown", "reason", "client_check"), 120))
		for _, source := range rows(report["sources"]) {
			s.print("  Protected %s  %s (%s)  %s\n", single(str(source["scope"]), 240), single(label(source, "unknown", "reference_status"), 80), single(str(source["coverage"]), 60), single(label(source, "", "inspection_issue", "unchecked", "message"), 200))
		}
	}
	show, _ := visible(targets, n)
	for _, r := range show {
		s.print("  [%s] engine=%s project=%s record=%s title=%s\n", single(label(r, "unknown", "classification"), 0), single(label(r, "None", "engine"), 0), single(label(obj(r["project_key"]), "-", "display_name", "value"), 0), single(label(r, "-", "record_id"), 0), single(label(r, "(untitled)", "display_name"), 0))
	}
	s.blockers(d)
	for _, v := range rows(d["store_errors"]) {
		if v["blocks_inventory"] == false {
			s.diagnostic("  Cleanup restriction: %s\n", human(str(v["message"])))
		}
	}
}
func (s *streams) failure(command string, d doc, o map[string][]string) {
	if e := obj(d["error"]); e != nil {
		if command == "scan" && e["type"] == "thread_selection_error" {
			sel := str(e["selector"])
			ms := list(e["matches"])
			reason := "is invalid"
			switch e["kind"] {
			case "not_found":
				reason = "matched no findings"
			case "ambiguous":
				reason = fmt.Sprintf("matched multiple targets (total %d)", len(ms))
			}
			msg := fmt.Sprintf("Conversation selector \"%s\" %s", sel, reason)
			if len(ms) > 0 {
				parts := []string{}
				homes := list(e["homes"])
				for i, v := range ms {
					x := shortID(str(v))
					if i < len(homes) {
						x += " @ " + str(homes[i])
					}
					parts = append(parts, x)
				}
				msg += ": " + strings.Join(parts, ", ")
			}
			s.diagnostic("Error: %s\n", human(msg))
			s.scanErrors(d)
			return
		}
		s.diagnostic("Error: %s: %s\n", display(label(e, "RuntimeError", "type"), 160), human(label(e, "unknown", "message")))
		return
	}
	msg := str(d["error"])
	if msg == "native_session_thread_selector_unsupported" {
		engine := "Pi"
		if last(o, "platform") == "claude" {
			engine = "Claude"
		}
		s.diagnostic("Error: ActionSelectionError: %s records does not accept --thread-id. List native sessions and select with delete --session-id or --action-id.\n", engine)
		return
	}
	s.diagnostic("Error: %s\n", human(msg))
}
