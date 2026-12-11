package maintenance

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func TestWorkBuddyDiagnosticEnvelopes(t *testing.T) {
	r := &review{cutoff: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC).UnixNano()}
	const sdk = "logs/2020-01-01/sdk/conversations/"
	const conversation = sdk + "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee.log"
	const mark = "logs/perf/worker-startup-20200101-000000.jsonl"
	const meta = `2020-01-01T00:00:00Z list {"filter":{"transport":"local","page":1}}`
	const payload = `2020-01-01T00:00:01Z list {"filter":{"messages":["body"]}}`
	const high = `2020-01-01T00:00:00Z LOCAL_HTTP_CONNECTION >> highfreq `
	const timing = `[2020-01-01T00:00:00Z] {"_type":"mark","phase":"boot","source":"daemon","proc":"daemon","data":`
	const migration = "logs/migration/migration-20200101.log"
	logger := "\n" + strings.Repeat("=", 80) + "\n  Session started at 2020-01-01T00:00:00.000Z\nLogger initialized at " + strings.ReplaceAll(migration, "/", "\\")
	for _, tc := range []struct {
		rel, body string
		valid     bool
	}{
		{sdk + "operation.log", meta + "\r\n", true},
		{sdk + "operation.log", meta + "\n" + payload, false},
		{sdk + "__cloud__.log", meta, false},
		{conversation, high + `{"line":"[LocalHttpConnection] request ok {\"status\":\"ok\"}"}`, true},
		{conversation, high + `{"line":"[LocalHttpConnection] request ok {\"content\":\"private\"}"}`, false},
		{conversation, high + `{"blocks":[{"type":"text","missing":[]}]}`, true},
		{conversation, high + `{"blocks":[{"type":"text","missing":["prompt"]}]}`, false},
		{conversation, high + `{"status":"ok","status":"conflicting"}`, false},
		{conversation, strings.Replace(meta, "2020", "2099", 1), false},
		{mark, timing + `{"blockCount":2}}`, true},
		{mark, timing + `[{"child":{"toolResult":true}}]}`, false},
		{migration, logger, false},
		{migration, logger + "\n=== Migration Completed ===\nStatus: SUCCESS", true},
		{"logs/editor_sdk/editor_sdk.log", "\x1b[32m2020-01-01 00:00:00.001 [123] I/SDK:GET /health\x1b[39m\n", true},
		{"logs/startup/2020-01-01/123-123456.log", "[2020-01-01T00:00:00Z] [+20ms] === Process started === pid=123 argv=[]", true},
		{"logs/sandbox/20200101/sandbox_center_123_222.log", "[2020/01/01 00:00:00.123][123][sandbox-gc][I] diagnostic", true},
	} {
		if r.wbText(tc.rel, []byte(tc.body)) != tc.valid {
			t.Errorf("unexpected qualification for %s with %s", tc.rel, tc.body)
		}
	}
	for _, rel := range []string{"logs/2024-02-30/sdk", sdk + "00000000-0000-4000-8000-000000000002.log"} {
		if old, err := r.wbOldDates(rel); old || err == nil {
			t.Error("invalid date accepted", rel)
		}
	}
	if old, err := r.wbOldDates("logs/sandbox/20990101"); old || err != nil {
		t.Error("future date selected")
	}
}

func TestWorkBuddyPaymentAndBufferProof(t *testing.T) {
	root := t.TempDir()
	p := profile{client: "workbuddy", root: root}
	const prefix = "logs/weixinpay/weixinpay_20200101"
	const buffer = "logs/sandbox/20200101/sandbox_gc_1.mmap3"
	frame := make([]byte, 82)
	frame[0], frame[3], frame[4], frame[5] = 7, 12, 12, 8
	copy(frame[73:], "payload!")
	for name, data := range map[string][]byte{prefix + ".xlog": frame, prefix + ".seq": []byte("2"), buffer: make([]byte, 150*1024)} {
		write(t, filepath.Join(root, name), data)
	}
	freeze := func(opts map[string][]string) *preparedProfile {
		t.Helper()
		f, e := frozenProfile(p, []string{"logs"}, time.Now().Add(time.Hour).UnixNano(), opts)
		if e != nil {
			t.Fatal(e)
		}
		return f
	}
	if f := freeze(nil); f.approved != 3 || len(maps(f.report["dependencies"])) != 0 {
		t.Fatal(f.report)
	}
	if f := freeze(map[string][]string{"exclude_path": {prefix + ".xlog"}}); f.approved != 2 || len(maps(f.report["dependencies"])) != 1 {
		t.Fatal(f.report)
	}
	write(t, filepath.Join(root, prefix+".xlog"), frame[:len(frame)-1])
	write(t, filepath.Join(root, buffer), bytes.Repeat([]byte{1}, 150*1024))
	if f := freeze(nil); f.approved != 0 {
		t.Fatal(f.report)
	}
}

func TestWorkBuddyCrashScopeAndSecondWriterCheck(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "profile")
	authority := filepath.Join(tmp, "authority")
	write(t, filepath.Join(authority, "go.mod"), []byte("module github.com/SchweppesSoda/Ratel\n"))
	t.Setenv("RATEL_CHECKOUT", authority)
	const report = wbCrashDir + "/crash-report-daemon-123-20200101T000000.json"
	body := []byte(`{"launchedAt":"2020-01-01T00:00:00Z","pid":123,"processName":"daemon","versions":{},"platform":"win32","arch":"x64","appVersion":"5.12.3","entries":[{"timestamp":"2020-01-01T00:00:01Z","type":"crash","errorName":"exit","errorMessage":"synthetic"}],"droppedCount":0}`)
	input := map[string][]byte{report: body, wbCursor: []byte(`{"files":{}}`)}
	old := time.Now().Add(-40 * 24 * time.Hour)
	for rel, data := range input {
		name := filepath.Join(root, rel)
		write(t, name, data)
		if err := os.Chtimes(name, old, old); err != nil {
			t.Fatal(err)
		}
	}
	p := profile{client: "workbuddy", root: root}
	cat := []string{"logs"}
	cutoff := time.Now().Add(-14 * 24 * time.Hour).UnixNano()
	for _, bad := range []map[string][]string{
		{"discard_diagnostic": {wbCursor}},
		{"discard_diagnostic": {report, wbCursor}, "exclude_path": {"logs"}},
		{"discard_diagnostic": {"projects/messages.jsonl"}},
	} {
		if _, e := frozenProfile(p, cat, cutoff, bad); e == nil {
			t.Fatal("accepted incomplete or conflicting discard", bad)
		}
	}
	if f, e := frozenProfile(p, cat, cutoff, nil); e != nil || f.approved != 0 {
		t.Fatal(f, e)
	}
	single := map[string][]string{"discard_diagnostic": {report}}
	if f, e := frozenProfile(p, cat, cutoff, single); e != nil || f.approved != 1 || len(maps(f.report["dependencies"])) != 1 {
		t.Fatal(f, e)
	}
	opts := map[string][]string{"client": {"workbuddy"}, "category": cat, "root": {root}, "discard_diagnostic": {report, wbCursor}, "plan": {filepath.Join(tmp, "plan.json")}}
	result := command(t, "plan", opts, 0)
	doc, e := legacy.ReadPlan(value(result["plan_path"]))
	if e != nil {
		t.Fatal(e)
	}
	op, e := bound(doc)
	if e != nil || len(op.files) != 2 || len(maps(op.scope["approved_directory_metadata"])) != 2 {
		t.Fatal(e, doc)
	}
	if !slices.Equal(stringValues(op.scope["discard_diagnostics"]), []string{wbCursor, report}) {
		t.Fatal(op.scope)
	}
	if isWindows {
		checks := 0
		blocked, e := op.executeCrashGroup(func(string) error {
			checks++
			if checks == 2 {
				return errors.New("workbuddy_writer_running")
			}
			return nil
		})
		reasons := maps(blocked["blockers"])
		if e != nil || checks != 2 || blocked["goal_status"] != "blocked" || blocked["modified"] != false || blocked["mutation_started"] != false || len(reasons) != 1 || reasons[0]["blocker_code"] != "workbuddy_writer_running" {
			t.Fatal(checks, blocked, e)
		}
		for rel, original := range input {
			if data, err := os.ReadFile(filepath.Join(root, rel)); err != nil || !bytes.Equal(data, original) {
				t.Error(rel, err)
			}
		}
		applied, e := op.executeCrashGroup(func(string) error { return nil })
		if e != nil || applied["goal_status"] != "complete" || applied["modified"] != true {
			t.Fatal(applied, e)
		}
		if entries, e := os.ReadDir(filepath.Join(root, wbCrashDir)); e != nil || len(entries) != 0 {
			t.Error(entries, e)
		}
	}
}
