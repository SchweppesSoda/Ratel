package cindyrecords

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func TestCindyLegacyDatabaseRouting(t *testing.T) {
	o, n, registry := ownerTestStore(t)
	owner := sum([]byte("owner"))
	for _, name := range []string{"cindy-owner.db", "xdt-maker-owner.db"} {
		if got := legacy.CindyOwnerDigest(name); got != owner {
			t.Fatal(name, got)
		}
	}
	for _, name := range []string{"cindy.db", "xdt-maker.db", "cindy-local-v1.db", "xdt-maker-local-v1.db", "xdt-maker-owner.db.bak"} {
		if got := legacy.CindyOwnerDigest(name); got != "" {
			t.Fatal(name, got)
		}
	}
	db := filepath.Join(n.root, "xdt-maker-owner.db")
	if err := os.Rename(n.db, db); err != nil {
		t.Fatal(err)
	}
	o["cindy_db"] = []string{db}
	other := filepath.Join(filepath.Dir(n.root), "other-account")
	rollout := indexedTestRollout(t, n.home, threadA)
	indexedTestRollout(t, other, threadA)
	account := "cindy-" + owner[:12] + "-" + threadB
	writeCindyTestJSON(t, registry, doc{"bindings": doc{"openai:native:" + threadA: doc{"providerId": "openai", "accountId": account}},
		"pools": doc{"openai": doc{"accounts": []doc{{"id": account, "linkedLogin": doc{"directory": n.home, "identity": "example", "accountKey": strings.Repeat("a", 64)}}}}}})
	index := filepath.Join(n.root, "codex-accounts", owner, "thread-index", "locations", threadA+".json")
	writeCindyTestJSON(t, index, doc{"threadId": threadA, "path": rollout})
	for _, home := range []string{other, n.home} {
		o["cindy_codex_home"] = []string{home}
		o["record_id"] = []string{"A"}
		v, exit := Records(o)
		m := v.(doc)
		rows, ok := m["targets"].([]doc)
		if exit != 0 || !ok || len(rows) != 1 {
			t.Fatal(m["blockers"])
		}
		row := rows[0]
		o["record_id"] = []string{"A", threadA}
		f, err := CindyJointPlan(o)
		if home == other {
			if row["classification"] != "unverified" || row["record_key"] != nil || err == nil || err.Error() != "cindy_joint_historical_account_mismatch" {
				t.Fatal(row["classification"], err)
			}
			continue
		}
		if err != nil || row["classification"] != "healthy" || cindyObj(f["accounts"])["path"] != registry || cindyObj(cindyObj(f["thread_locations"])[threadA])["path"] != index {
			t.Fatal(row["classification"], err)
		}
		// A real location directory also exercises the legacy child-batch
		// scope check, which derives the owner independently of the frontend.
		p := cindyTestParent(t, "joint-cindy-xdt", o, f)
		calls := 0
		result, err := cindyJointFront("apply", p, func(*hostfs.FileTransaction, func() error) error { calls++; return nil }, func() error { return nil })
		if err != nil || calls != 1 || result["goal_status"] != "complete" {
			t.Fatal(calls, result, err)
		}
		if _, err = os.Lstat(index); !os.IsNotExist(err) {
			t.Fatal("selected index remains", err)
		}
	}
}

func TestCindyLegacyDatabaseFrozenRegistry(t *testing.T) {
	o, path := cindyFixture(t)
	root := filepath.Dir(path)
	db := filepath.Join(root, "xdt-maker-owner.db")
	if err := os.Rename(path, db); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "codex-home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	o["cindy_db"], o["cindy_codex_home"] = []string{db}, []string{home}
	f, img, err := cindyBefore(o, false)
	if err != nil {
		t.Fatal(err)
	}
	// The original xdt writer did not recognize the owner prefix and froze
	// neither a subscription file nor thread locations.
	f["accounts"] = doc{}
	delete(f, "thread_locations")
	delete(f["actions"].([]doc)[1], "thread_location_directory")
	p := cindyTestParent(t, "joint-cindy-old-xdt", o, f)
	want := str(p["plan_sha256"])
	for _, verb := range []string{"status", "verify", "apply"} {
		r, err := CindyJointFront(verb, p, func(*hostfs.FileTransaction, func() error) error {
			t.Fatal("old accountless approval dispatched")
			return nil
		})
		if verb == "apply" {
			if err == nil || err.Error() != "cindy_joint_fresh_registry_approval_required" || r["mutation_started"] != false {
				t.Fatal(verb, r, err)
			}
		} else if err != nil || r["goal_status"] != "ready" {
			t.Fatal(verb, r, err)
		}
	}
	owner := sum([]byte("owner"))
	registry := filepath.Join(root, "owners", owner[:20], "subscription-accounts.json")
	writeCindyTestJSON(t, registry, doc{"bindings": doc{}})
	r, err := CindyJointFront("verify", p, nil)
	if err == nil || err.Error() != "cindy_joint_registry_outside_original_approval" || r["goal_status"] != "blocked" {
		t.Fatal(r, err)
	}
	if err = os.WriteFile(db, img.new, 0600); err != nil {
		t.Fatal(err)
	}
	if err = cindyAfter(o, cindyObj(p["frontend"])); err != nil {
		t.Fatal("old committed image", err)
	}
	index := filepath.Join(root, "codex-accounts", owner, "thread-index", "locations", threadA+".json")
	writeCindyTestJSON(t, index, doc{"threadId": threadA, "path": filepath.Join(home, "sessions", "synthetic.jsonl")})
	if err = cindyAfter(o, cindyObj(p["frontend"])); err == nil || err.Error() != "cindy_thread_location_outside_original_approval" {
		t.Fatal("unapproved location", err)
	}
	if got, err := legacy.PlanHash(p); err != nil || got != want {
		t.Fatal("historical approval changed", err)
	}
}
