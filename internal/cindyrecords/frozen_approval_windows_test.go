package cindyrecords

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func historicalCindyFixture(t *testing.T) (options, doc, controllerImage, string) {
	t.Helper()
	o, db := cindyFixture(t)
	root := filepath.Dir(db)
	owner := sum([]byte("owner"))
	named := filepath.Join(root, "cindy-owner.db")
	if err := os.Rename(db, named); err != nil {
		t.Fatal(err)
	}
	nativeHome := filepath.Join(root, "codex-home")
	locationDir := filepath.Join(root, "codex-accounts", owner, "thread-index", "locations")
	registry := filepath.Join(root, "owners", owner[:20], "subscription-accounts.json")
	for _, dir := range []string{nativeHome, locationDir, filepath.Dir(registry)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	o["cindy_db"], o["cindy_codex_home"] = []string{named}, []string{nativeHome}
	if err := os.WriteFile(registry, []byte("{\"bindings\":{}}"), 0600); err != nil {
		t.Fatal(err)
	}
	f, img, err := cindyBefore(o, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkCindyWriteApproval(o, f); err != nil {
		t.Fatal("new approval was refused", err)
	}
	// These are the fields the previous release froze, before location
	// witnesses and membership leases were added for named owners.
	delete(f, "thread_locations")
	delete(f["actions"].([]doc)[1], "thread_location_directory")
	f["approved_directory_metadata"] = f["approved_directory_metadata"].([]doc)[:2]
	return o, f, img, registry
}

func TestCindyHistoricalUnstartedApproval(t *testing.T) {
	o, f, _, _ := historicalCindyFixture(t)
	p := cindyTestParent(t, "joint-cindy-historical", o, f)
	original := p["plan_sha256"]
	for _, verb := range []string{"status", "verify", "apply"} {
		r, err := CindyJointFront(verb, p, func(*hostfs.FileTransaction, func() error) error {
			t.Fatal("old approval dispatched native work")
			return nil
		})
		if verb == "apply" {
			if err == nil || err.Error() != "cindy_joint_fresh_location_approval_required" || r["goal_status"] != "blocked" {
				t.Fatal(verb, r, err)
			}
		} else if err != nil || r["goal_status"] != "ready" {
			t.Fatal(verb, r, err)
		}
		if r["modified"] != false || r["mutation_started"] != false {
			t.Fatal(r)
		}
		hash, err := legacy.PlanHash(p)
		if err != nil || hash != original {
			t.Fatal("original approval changed", err)
		}
	}
	n, err := jointNamespace(o)
	if err != nil {
		t.Fatal(err)
	}
	w, err := (cindyLocationReader{}).read(n, threadA)
	if err != nil {
		t.Fatal(err)
	}
	path := str(w["path"])
	body := doc{"threadId": threadA, "path": filepath.Join(n.home, "sessions", "selected.jsonl")}
	raw, err := legacy.CanonicalJSON(body)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"status", "verify"} {
		r, err := CindyJointFront(verb, p, nil)
		if err == nil || err.Error() != "cindy_thread_location_outside_original_approval" || r["mutation_started"] != false {
			t.Fatal(verb, r, err)
		}
	}
}

func TestCindyCommittedFrozenRegistry(t *testing.T) {
	for _, tc := range []string{"different-owner-directory", "invalid-active-binding", "replacement", "changed-bytes", "outside-profile"} {
		t.Run(tc, func(t *testing.T) {
			o, f, img, path := historicalCindyFixture(t)
			n, err := jointNamespace(o)
			if err != nil {
				t.Fatal(err)
			}
			switch tc {
			case "different-owner-directory":
				other := filepath.Join(n.root, "owners", "another-owner-key", "subscription-accounts.json")
				if err = os.MkdirAll(filepath.Dir(other), 0700); err != nil {
					t.Fatal(err)
				}
				if err = os.Rename(path, other); err != nil {
					t.Fatal(err)
				}
				f["accounts"].(doc)["path"] = other
				if err = os.WriteFile(path, []byte("new registry at the default route"), 0600); err != nil {
					t.Fatal(err)
				}
			case "invalid-active-binding":
				body := []byte("{\"bindings\":{},\"pools\":{\"openai\":{\"accounts\":\"unsupported by the current resolver\"}}}")
				if err = os.WriteFile(path, body, 0600); err != nil {
					t.Fatal(err)
				}
				f["accounts"].(doc)["sha256"] = sum(body)
				if _, _, err = cindyBefore(o, false); err == nil {
					t.Fatal("new approval accepted invalid active pool")
				}
			case "replacement":
				raw, e := os.ReadFile(path)
				if e != nil {
					t.Fatal(e)
				}
				if err = os.Rename(path, path+".previous"); err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(path, raw, 0600); err != nil {
					t.Fatal(err)
				}
			case "changed-bytes":
				if err = os.WriteFile(path, []byte("{\"bindings\":{}}\n"), 0600); err != nil {
					t.Fatal(err)
				}
			case "outside-profile":
				f["accounts"].(doc)["path"] = filepath.Join(t.TempDir(), "subscription-accounts.json")
			}
			if err = os.WriteFile(n.db, img.new, 0600); err != nil {
				t.Fatal(err)
			}
			p := cindyTestParent(t, "joint-cindy-historical", o, f)
			original := p["plan_sha256"]
			err = cindyAfter(o, cindyObj(p["frontend"]))
			valid := tc == "different-owner-directory" || tc == "invalid-active-binding"
			if (err == nil) != valid {
				t.Fatal(tc, err)
			}
			digest, e := legacy.PlanHash(p)
			if e != nil || digest != original {
				t.Fatal("original approval changed", e)
			}
		})
	}
}

func TestCindyHistoricalApprovalWithinProfileLease(t *testing.T) {
	o, f, _, _ := historicalCindyFixture(t)
	root := last(o, "cindy_root")
	dir := filepath.Join(root, "codex-accounts", sum([]byte("owner")), "thread-index", "locations")
	for dir != root {
		if err := os.Remove(dir); err != nil {
			t.Fatal(err)
		}
		dir = filepath.Dir(dir)
	}
	p := cindyTestParent(t, "joint-cindy-original-scope", o, f)
	r, err := cindyJointFront("apply", p, func(_ *hostfs.FileTransaction, seal func() error) error {
		if err := os.Mkdir(filepath.Join(root, "codex-accounts"), 0700); err == nil {
			t.Fatal("unapproved location writer passed the profile guard")
		}
		return seal()
	}, func() error { return nil })
	if err != nil || r["goal_status"] != "complete" {
		t.Fatal(r, err)
	}
	if _, err := os.Lstat(filepath.Join(root, "codex-accounts")); !os.IsNotExist(err) {
		t.Fatal("absence guard survived the commit", err)
	}
}
