package remote

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func workerCall(t *testing.T, q object) (object, int) {
	t.Helper()
	b, e := json.Marshal(q)
	if e != nil {
		t.Fatal(e)
	}
	var out bytes.Buffer
	c := Worker(bytes.NewReader(b), &out, nil)
	doc, e := decode(out.Bytes())
	if e != nil {
		t.Fatal(e)
	}
	return doc, c
}
func localTransport(t *testing.T) transport {
	t.Helper()
	return func(host, cmd string, data []byte, timeout time.Duration, limit int) (int, []byte, error) {
		switch cmd {
		case "echo " + shellMarker:
			return 0, []byte(shellMarker + "\r\n"), nil
		case "ratel --version":
			return 0, []byte(managerVersion + "\r\n"), nil
		case "ratel remote-worker":
			var out bytes.Buffer
			c := Worker(bytes.NewReader(data), &out, nil)
			return c, out.Bytes(), nil
		default:
			t.Fatalf("unapproved remote command %q", cmd)
			return 1, nil, nil
		}
	}
}
func TestWorkerValidatesEnvelopeBeforeObservation(t *testing.T) {
	root := t.TempDir()
	base := object{"protocol": protocol, "verb": "doctor", "destination": "qa", "client": "claude", "root": root}
	tests := []struct {
		name, key string
		value     any
		errorCode string
	}{
		{"reject extraneous", "clients_closed", true, "remote_request_invalid"},
		{"local over stdin", "destination", "@local", "remote_local_owner_transport_mismatch"},
		{"reject SSH option", "destination", "-Funsafe", "remote_request_invalid"},
		{"no executable input", "codex_bin", root, "remote_request_invalid"},
		{"unsupported protocol", "protocol", "invented", "remote_request_invalid"},
		{"reject control character", "root", "a\nb", "remote_request_invalid"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			q := object{}
			for k, v := range base {
				q[k] = v
			}
			q[tc.key] = tc.value
			doc, c := workerCall(t, q)
			if c == 0 || doc["error"] != tc.errorCode || doc["request_sha256"] != digest(q) {
				t.Fatal(c, doc)
			}
		})
	}
	for _, raw := range [][]byte{[]byte(`{"client":"pi","client":"claude"}`), []byte{0xff}, bytes.Repeat([]byte{'X'}, maxRequest+1), []byte(`{}{}`)} {
		var out bytes.Buffer
		if c := Worker(bytes.NewReader(raw), &out, nil); c == 0 {
			t.Fatal("bad input accepted")
		}
		v, e := decode(out.Bytes())
		if e != nil || v["goal_status"] != "blocked" || has(v, "request_sha256") {
			t.Fatal(v, e)
		}
	}
	list, e := os.ReadDir(root)
	if e != nil || len(list) != 0 {
		t.Fatal(list, e)
	}
}

func TestCanonicalWireBytes(t *testing.T) {
	v := object{"z": nil, "a": "中文 <>&\u2028\u2029", "b": `\u2028`}
	b, e := canonical(v)
	want := "{\"a\":\"中文 <>&\u2028\u2029\",\"b\":\"\\\\u2028\",\"z\":null}"
	if e != nil || string(b) != want {
		t.Fatalf("%q %q %v", b, want, e)
	}
}

func TestDiagnosticSeparatesStagesAndOwner(t *testing.T) {
	opts := map[string][]string{"ssh_host": {"qa"}, "client": {"claude"}, "root": {t.TempDir()}}
	out, c := run([]string{"remote", "doctor"}, opts, localTransport(t), io.Discard)
	if c != 0 || out["goal_status"] != "complete" {
		t.Fatal(c, out)
	}
	opts["owner"] = []string{strings.Repeat("0", 64)}
	out, c = run([]string{"remote", "doctor"}, opts, localTransport(t), io.Discard)
	if c != 1 || out["error"] != "store_identity_changed" || out["owner"] == nil {
		t.Fatal(c, out)
	}
	opts["owner"] = nil
	opts["root"] = []string{filepath.Join(opts["root"][0], "absent")}
	out, c = run([]string{"remote", "doctor"}, opts, localTransport(t), io.Discard)
	if c != 1 || out["error"] != "store_path_or_identity_file_missing" || out["owner"] != nil {
		t.Fatal(c, out)
	}
	opts["owner"] = []string{"bad"}
	out, c = run([]string{"remote", "doctor"}, opts, func(string, string, []byte, time.Duration, int) (int, []byte, error) {
		t.Fatal("network called before validating owner")
		return 1, nil, nil
	}, io.Discard)
	if c != 1 || out["error"] != "invalid_expected_store_id" {
		t.Fatal(c, out)
	}
}

func TestLostApplyIsNotReplayed(t *testing.T) {
	q := object{"protocol": protocol, "verb": "apply", "destination": "test", "client": "pi", "root": "/holder", "owner": strings.Repeat("a", 64), "operation_id": "original-op", "approval": strings.Repeat("b", 64), "clients_closed": true}
	calls := 0
	r, c := exchange(q, func(host, cmd string, raw []byte, d time.Duration, n int) (int, []byte, error) {
		calls++
		rq, e := decode(raw)
		if e != nil || rq["operation_id"] != "original-op" || rq["verb"] != "apply" || d != 0 || cmd != "ratel remote-worker" {
			t.Fatal(rq, e)
		}
		return 1, nil, errors.New("EOF after worker commit")
	}, false)
	if calls != 1 || c != 1 || r["goal_status"] != "unknown" || r["operation_id"] != "original-op" {
		t.Fatal(calls, c, r)
	}
	// A changed hash or operation id cannot be accepted as a known result.
	for _, k := range []string{"request_sha256", "operation_id", "approval", "destination"} {
		r, c = exchange(q, func(string, string, []byte, time.Duration, int) (int, []byte, error) {
			doc := object{"protocol": protocol, "request_sha256": digest(q), "operation_id": q["operation_id"], "destination": "test", "approval": q["approval"], "owner": object{"client": "pi", "store_id": q["owner"]}}
			doc[k] = "unrelated"
			b, _ := canonical(doc)
			return 0, b, nil
		}, false)
		if c != 1 || r["goal_status"] != "unknown" {
			t.Fatal(k, c, r)
		}
	}
}

func TestUnapprovedWritePreservesNeighbours(t *testing.T) {
	root := t.TempDir()
	t.Setenv("RATEL_CHECKOUT", t.TempDir())
	for _, n := range []string{"chosen", "keeper"} {
		if e := os.WriteFile(filepath.Join(root, n), []byte("unchanged"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	q := object{"protocol": protocol, "verb": "apply", "destination": "q", "client": "claude", "root": root, "operation_id": "op1", "approval": strings.Repeat("c", 64), "clients_closed": true}
	host, e := os.Hostname()
	if e != nil {
		t.Fatal(e)
	}
	identity, e := owner(q, host)
	if e != nil {
		t.Fatal(e)
	}
	q["owner"] = identity["store_id"]
	r, c := workerCall(t, q)
	if c != 1 || r["goal_status"] != "unknown" || r["error"] != "remote_frozen_scope_invalid" || r["operation_id"] != "op1" {
		t.Fatal(c, r)
	}
	for _, n := range []string{"chosen", "keeper"} {
		b, e := os.ReadFile(filepath.Join(root, n))
		if e != nil || string(b) != "unchanged" {
			t.Fatal(n, e)
		}
	}
}

func TestPiListingAndIsolation(t *testing.T) {
	agent := t.TempDir()
	root := t.TempDir()
	home := t.TempDir()
	for _, k := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(k, home)
	}
	t.Setenv("PI_SESSION_FILE", "")
	for _, n := range []string{"chosen", "keeper"} {
		path := filepath.Join(root, n+".jsonl")
		if e := os.WriteFile(path, []byte("{\"type\":\"session\",\"id\":\""+n+"\",\"version\":3}\n{\"type\":\"message\",\"body\":\"private-sentinel\"}\n"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	opts := map[string][]string{"local": {"true"}, "client": {"pi"}, "root": {root}, "pi_agent_dir": {agent}, "progress": {"true"}}
	var stderr bytes.Buffer
	r, c := run([]string{"remote", "records"}, opts, nil, &stderr)
	b, _ := canonical(r)
	if c != 0 || r["goal_status"] != "complete" || !strings.Contains(string(b), "chosen") || !strings.Contains(string(b), "keeper") || strings.Contains(string(b), "private-sentinel") || strings.Contains(stderr.String(), "private-sentinel") || len(bytes.Split(bytes.TrimSpace(stderr.Bytes()), []byte{'\n'})) != 2 {
		t.Fatal(c, string(b), stderr.String())
	}
	if e := os.MkdirAll(filepath.Join(root, "project", "nested"), 0700); e != nil {
		t.Fatal(e)
	}
	r, c = run([]string{"remote", "records"}, opts, nil, io.Discard)
	if c == 0 || r["error"] != "remote_native_inventory_incomplete" {
		t.Fatal(c, r)
	}
}

func TestCappedResponse(t *testing.T) {
	var w cappedOutput
	w.limit = 3
	n, e := w.Write([]byte("abcdef"))
	if n != 6 || e != nil || w.String() != "abc" || !w.overflow {
		t.Fatal(n, e, w.String())
	}
}
