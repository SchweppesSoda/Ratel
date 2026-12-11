package maintenance

import (
	"errors"
	"fmt"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func command(t *testing.T, verb string, opts map[string][]string, expected int) object {
	t.Helper()
	r, code := Run([]string{"maintenance", verb}, opts)
	if code != expected {
		t.Fatalf("%s returned %d, wanted %d: %#v", verb, code, expected, r)
	}
	return r.(object)
}
func approved(plan object) map[string][]string {
	return map[string][]string{"plan": {value(plan["plan_path"])}, "plan_sha256": {value(plan["plan_sha256"])}, "clients_closed": {"true"}}
}
func TestFileOperation(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "test-store")
	co := filepath.Join(tmp, "authority")
	write(t, filepath.Join(co, "go.mod"), []byte("module github.com/SchweppesSoda/Ratel\n"))
	t.Setenv("RATEL_CHECKOUT", co)
	cache := filepath.Join(root, "Cache", "Cache_Data")
	index := filepath.Join(cache, "index")
	data := filepath.Join(cache, "data_0")
	write(t, index, []byte{0xc3, 0xca, 3, 0xc1, 0, 0, 3, 0})
	write(t, data, []byte("fixture"))
	neighbor := filepath.Join(root, "neighbour.dat")
	write(t, neighbor, []byte("unselected"))
	opts := map[string][]string{"client": {"cindy"}, "category": {"caches"}, "root": {root}, "plan": {filepath.Join(tmp, "plan.json")}}
	p := command(t, "plan", opts, 0)
	if n, _ := count(mapValue(p["counts"])["approved_file_count"]); n != 2 {
		t.Fatal(p)
	}
	st := command(t, "status", map[string][]string{"root": {root}, "operation_id": {value(p["operation_id"])}}, 3)
	if maps(st["blockers"])[0]["blocker_code"] != "maintenance_not_applied" {
		t.Fatal(st)
	}
	call := approved(p)
	call["plan_sha256"] = []string{"BAD"}
	b := command(t, "apply", call, 3)
	if maps(b["blockers"])[0]["blocker_code"] != "maintenance_approved_hash_required" || b["modified"] != false {
		t.Fatal(b)
	}
	if !isWindows {
		b = command(t, "apply", approved(p), 3)
		if maps(b["blockers"])[0]["blocker_code"] != "maintenance_windows_exclusion_required" {
			t.Fatal(b)
		}
		return
	}
	write(t, data, []byte("modified after review"))
	b = command(t, "apply", approved(p), 3)
	if maps(b["blockers"])[0]["blocker_code"] != "maintenance_plan_drift" || b["modified"] != false {
		t.Fatal(b)
	}
	if _, e := os.Stat(index); e != nil {
		t.Fatal(e)
	}
	// Acquire a fresh approval after drift. The previous blocked operation
	// remains recoverable and cannot authorize the second observation.
	opts["plan"] = []string{filepath.Join(tmp, "fresh.json")}
	p2 := command(t, "plan", opts, 0)
	applied := command(t, "apply", approved(p2), 0)
	if applied["goal_status"] != "complete" || applied["modified"] != true || applied["mutation_started"] != true {
		t.Fatal(applied)
	}
	if applied["counts"].(object)["verified_removed_logical_bytes"] != int64(29) {
		t.Logf("native result %v", applied["counts"])
	}
	for _, v := range []string{index, data} {
		if _, e := os.Stat(v); !errors.Is(e, os.ErrNotExist) {
			t.Fatal(v, e)
		}
	}
	if got, e := os.ReadFile(neighbor); e != nil || string(got) != "unselected" {
		t.Fatal(got, e)
	}
	q := map[string][]string{"plan": {value(p2["plan_path"])}}
	replay := command(t, "apply", approved(p2), 0)
	if replay["goal_status"] != "complete" {
		t.Fatal(replay)
	}
	if command(t, "status", q, 0)["goal_status"] != "complete" {
		t.Fatal("status")
	}
	j, e := legacy.LookupBatch(root, value(p2["operation_id"]))
	if e != nil {
		t.Fatal(e)
	}
	marks := []string{}
	for _, ev := range j.Events {
		marks = append(marks, value(ev["event"]))
	}
	t.Logf("durable journal root=%s id=%s events=%v", root, p2["operation_id"], marks)
	for _, name := range []string{"plan_accepted", "mutation_started", "mutation_observed", "verified", "operation_finished"} {
		if !contains(marks, name) {
			t.Fatal(marks)
		}
	}
	write(t, data, []byte("adjacent replacement"))
	verify := command(t, "verify", q, 3)
	if verify["goal_status"] != "unknown" || verify["modified"] != true {
		t.Fatal(verify)
	}
	got, e := os.ReadFile(data)
	if e != nil || string(got) != "adjacent replacement" {
		t.Fatal(e, string(got))
	}
}

func TestExecutionDisposesOnlyAcquiredObjects(t *testing.T) {
	if !isWindows {
		t.Skip("native exclusion is Windows-specific")
	}
	tmp := t.TempDir()
	root := filepath.Join(tmp, "native")
	co := filepath.Join(tmp, "checkout")
	write(t, filepath.Join(co, "go.mod"), []byte("module github.com/SchweppesSoda/Ratel\n"))
	t.Setenv("RATEL_CHECKOUT", co)
	paths := []string{"2020-01-01.log", "2020-01-02.log"}
	for _, s := range paths {
		path := filepath.Join(root, "logs", s)
		write(t, path, []byte("[2020-01-01 10:00:00] [INFO] test\n"))
		old := time.Unix(1590000000, 0)
		if e := os.Chtimes(path, old, old); e != nil {
			t.Fatal(e)
		}
	}
	p := command(t, "plan", map[string][]string{"client": {"paseo"}, "category": {"logs"}, "root": {root}}, 0)
	doc, e := legacy.ReadPlan(value(p["plan_path"]))
	if e != nil {
		t.Fatal(e)
	}
	op, e := bound(doc)
	if e != nil {
		t.Fatal(e)
	}
	// Inject a loss immediately after the first real disposition while under
	// shared root admission; the second approved file remains present.
	result, e := legacy.ExecuteBatch(root, doc, func(mark legacy.Checkpoint) (legacy.BatchResult, error) {
		return op.execute(func(aid, stage string, modified bool) error {
			if e := mark(aid, stage, modified); e != nil {
				return e
			}
			if stage == "mutation_observed" {
				return fmt.Errorf("synthetic_write_interruption")
			}
			return nil
		})
	})
	if e != nil || result["goal_status"] != "unknown" || result["mutation_started"] != true || result["modified"] != true {
		t.Fatal(e, result)
	}
	if _, e := os.Stat(filepath.Join(root, "logs", paths[0])); !errors.Is(e, os.ErrNotExist) {
		t.Fatal(e)
	}
	if _, e := os.Stat(filepath.Join(root, "logs", paths[1])); e != nil {
		t.Fatal(e)
	}
	r := command(t, "verify", map[string][]string{"root": {root}, "operation_id": {op.id}}, 3)
	if r["goal_status"] != "completed_with_residuals" || r["modified"] != true {
		t.Fatal(r)
	}
	residual := stringValues(r["residual_paths"])
	if len(residual) != 1 || residual[0] != "logs/"+paths[1] {
		t.Fatal(residual)
	}
	// Retrying apply can only return the retained result.
	r = command(t, "apply", approved(p), 3)
	if r["goal_status"] != "completed_with_residuals" {
		t.Fatal(r)
	}
	if _, e := os.Stat(filepath.Join(root, "logs", paths[1])); e != nil {
		t.Fatal(e)
	}
}
