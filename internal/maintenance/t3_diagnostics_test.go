package maintenance

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func TestT3MaintenanceRefusesWriterAppearingAfterFileLease(t *testing.T) {
	temp := t.TempDir()
	root := filepath.Join(temp, "profile")
	authority := filepath.Join(temp, "authority")
	write(t, filepath.Join(authority, "go.mod"), []byte("module github.com/SchweppesSoda/Ratel\n"))
	t.Setenv("RATEL_CHECKOUT", authority)
	service := []byte("{\"message\":\"log\",\"level\":\"INFO\",\"timestamp\":\"stamp\",\"annotations\":{},\"spans\":{},\"fiberId\":\"1\"}\r\n")
	allowed := filepath.Join(root, "userdata", "logs", "server-child.log")
	mixed := filepath.Join(root, "userdata", "logs", "relay-client.ndjson")
	mixedBytes := append(bytes.Clone(service), []byte("{\"role\":\"user\"}\n")...)
	write(t, allowed, service)
	write(t, mixed, mixedBytes)
	old := time.Now().Add(-30 * 24 * time.Hour)
	for _, path := range []string{allowed, mixed} {
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	p := command(t, "plan", map[string][]string{"client": {"t3code"}, "category": {"logs"}, "root": {root}, "plan": {filepath.Join(temp, "plan.json")}}, 0)
	doc, err := legacy.ReadPlan(value(p["plan_path"]))
	if err != nil {
		t.Fatal(err)
	}
	op, err := bound(doc)
	if err != nil || len(op.files) != 1 || op.files[0]["path"] != "userdata/logs/server-child.log" {
		t.Fatalf("unexpected approved files: %v, %v", p, err)
	}
	if isWindows {
		calls := 0
		result, err := op.executeWithCensus(func(string, string, bool) error { t.Fatal("recorded a mutation while writer was active"); return nil }, func(string) error {
			calls++
			if calls == 2 {
				return errors.New("t3code_writer_running")
			}
			return nil
		})
		if err != nil || calls != 2 || result.Goal != "blocked" || result.Modified || len(result.Blockers) != 1 || result.Blockers[0]["blocker_code"] != "t3code_writer_running" {
			t.Fatalf("census calls=%d, result=%+v, err=%v", calls, result, err)
		}
	}
	for path, want := range map[string][]byte{allowed: service, mixed: mixedBytes} {
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("changed %s: %v", path, err)
		}
	}
}
