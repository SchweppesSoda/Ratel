package connection

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestFrozenConnectionAndExclusiveOutput(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "claude.exe")
	home := filepath.Join(root, "native")
	if e := os.Mkdir(home, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(binary, []byte("inert binary"), 0600); e != nil {
		t.Fatal(e)
	}
	dir := filepath.Join(root, "userdata")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	for _, target := range []string{"paseo", "t3code"} {
		t.Run(target, func(t *testing.T) {
			file := filepath.Join(dir, "settings.json")
			body := []byte("{\"defaultRuntimeMode\":\"keep\",\"other\":123}\n")
			if target == "paseo" {
				file = filepath.Join(dir, "config.json")
				body = []byte("\xef\xbb\xbf{\r\n  \"version\": 1, \"other\": \"unchanged\"\r\n}\r\n")
			}
			if e := os.WriteFile(file, body, 0600); e != nil {
				t.Fatal(e)
			}
			i := input{target, "claude-cindy", file, binary, home}
			path := filepath.Join(root, target+"-plan.json")
			plan, e := prepareFile(i, path)
			if e != nil {
				t.Fatal(e)
			}
			if _, e := prepareFile(i, path); e == nil {
				t.Fatal("replaced approved plan")
			}
			h := plan["plan_sha256"].(string)
			if _, e := apply(path, h, false); e != code("clients_not_closed") {
				t.Fatal(e)
			}
			if _, e := apply(path, "different", true); e != code("approval_mismatch") {
				t.Fatal(e)
			}
			lock := filepath.Join(dir, lockName)
			if e := os.WriteFile(lock, []byte("other writer"), 0600); e != nil {
				t.Fatal(e)
			}
			if _, e := apply(path, h, true); e != code("config_locked") {
				t.Fatal(e)
			}
			b, e := os.ReadFile(lock)
			if e != nil || string(b) != "other writer" {
				t.Fatal("competing lock changed")
			}
			if e := os.Remove(lock); e != nil {
				t.Fatal(e)
			}
			r, e := apply(path, h, true)
			if e != nil || r["status"] != "applied" {
				t.Fatal(r, e)
			}
			if _, e := apply(path, h, true); e != code("stale_plan") {
				t.Fatal("replayed approval", e)
			}
			next, e := prepare(i)
			if e != nil || next.plan["status"] != "already_configured" {
				t.Fatal(e, next.plan)
			}
			b, e = os.ReadFile(file)
			if e != nil || !bytes.Contains(b, []byte("\"other\"")) {
				t.Fatal("neighbor lost")
			}
			if !bytes.Equal(b, next.data) {
				t.Fatal("noop rewrites config")
			}
		})
	}
}

func TestOrderedRender(t *testing.T) {
	got, _, e := render([]byte("{\"version\":1,\"z\":1e-6,\"a\":0.0}"), "paseo", "claude-cindy", "/claude", "/home")
	if e != nil || !bytes.HasPrefix(got, []byte("{\n  \"version\": 1,\n  \"z\": 1e-06,\n  \"a\": 0.0,")) {
		t.Fatalf("%s %v", got, e)
	}
	for _, doc := range []string{`{"version":1,"version":1}`, `{"version":1,"z":"\ud800"}`} {
		if _, _, e := render([]byte(doc), "paseo", "claude-cindy", "/claude", "/home"); e != code("invalid_config") {
			t.Fatal(e)
		}
	}
}
