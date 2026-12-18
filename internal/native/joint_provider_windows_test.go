package native

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

// The frontend and provider are protocol doubles. Real Windows approval
// publication, cold reads, authorization and exclusion run on temporary stores.
func TestJointProviderRecovery(t *testing.T) {
	for _, failure := range []string{"none", "lost-reply", "verify", "hold", "before-commit", "after-commit", "independent-source", "blocked-status", "blocked-apply", "empty-proof", "malformed-blockers"} {
		t.Run(failure, func(t *testing.T) {
			root := isolatedOperationHome(t)
			profile := t.TempDir()
			attempts, commits := 0, 0
			held, inside := false, false
			nativeStatus := "ready"
			provider := JointProvider{
				Plan: func(o options, f doc, id, path, digest string) (doc, error) {
					return doc{"operation_id": id + "-1", "frontend_sha256": digest, "engine": "pi", "native_root": root, "native_ids": f["native_ids"],
						"actions": []doc{{"action_id": "native:A", "kind": "delete_pi_session"}}}, nil
				},
				Validate: func(child, f doc, o options, id, path, digest string) error {
					if child["native_root"] != root || val(o, "pi_session_dir") != root {
						return unproven
					}
					return nil
				},
				Step: func(verb string, p doc, timeout []string) (doc, error) {
					var err error
					if failure == "blocked-status" && verb == "status" {
						return doc{"goal_status": "ready", "modified": false, "mutation_started": false, "blockers": []doc{{"blocker_code": "changed"}}}, nil
					}
					switch verb {
					case "apply":
						if !inside || attempts != 0 {
							t.Fatal("dispatch outside the lease or repeated dispatch")
						}
						attempts++
						nativeStatus = "complete"
						if failure == "blocked-apply" {
							nativeStatus = "unknown"
							return doc{"goal_status": "complete", "modified": true, "mutation_started": true, "blockers": []doc{{"blocker_code": "unverified"}}}, nil
						}
						if failure == "lost-reply" {
							nativeStatus = "unknown"
							err = errors.New("reply lost")
						}
					case "verify":
						if failure == "empty-proof" {
							return doc{"goal_status": "complete", "mutation_started": false, "modified": false}, nil
						}
						if failure == "malformed-blockers" {
							return doc{"goal_status": "complete", "mutation_started": true, "modified": true, "blockers": "invalid"}, nil
						}
						if failure == "verify" {
							return doc{"goal_status": "unknown"}, unproven
						}
					}
					return doc{"goal_status": nativeStatus, "modified": attempts > 0, "mutation_started": attempts > 0}, err
				},
				Hold: func(doc) (func(), error) {
					if failure == "hold" {
						return nil, unproven
					}
					held = true
					return func() { held = false }, nil
				},
			}
			adapter := JointAdapter{
				Providers: map[string]JointProvider{"pi": provider},
				Plan: func(o options) (doc, error) {
					if len(o["pi_session_dir"]) > 0 {
						t.Fatal("native override leaked to frontend")
					}
					return doc{"profile": profile, "engine": "pi", "native_root": root, "native_ids": []string{"A"}, "record_ids": o["record_id"],
						"actions": []doc{{"kind": "delete_paseo_frontend", "action_id": "front:A"}}}, nil
				},
				Front: func(verb string, p doc, dispatch func() error) (doc, error) {
					if commits != 0 {
						return doc{"goal_status": "complete", "modified": true, "mutation_started": true}, nil
					}
					if verb != "apply" {
						return doc{"goal_status": "ready", "modified": false, "mutation_started": false}, nil
					}
					inside = true
					defer func() { inside = false }()
					if err := dispatch(); err != nil {
						return doc{"goal_status": "ready", "modified": false, "mutation_started": false}, err
					}
					if !held || nativeStatus != "complete" {
						t.Fatal("frontend permitted before native verification and hold")
					}
					if failure == "before-commit" {
						return nil, unproven
					}
					commits++
					if failure == "after-commit" {
						return doc{"goal_status": "unknown", "modified": true, "mutation_started": true}, unproven
					}
					return doc{"goal_status": "complete", "modified": true, "mutation_started": true}, nil
				},
			}
			call := func(words []string, o options) doc {
				v, _, handled := JointOperation(words, o, map[string]JointAdapter{"paseo": adapter})
				if !handled || held {
					t.Fatal("unhandled operation or leaked lease")
				}
				return v.(doc)
			}
			del := []string{"delete"}
			o := options{"client": {"paseo"}, "engine": {"pi"}, "paseo_bindings": {filepath.Join(profile, "bindings.json")}, "pi_session_dir": {root}, "record_id": {"front-A"}, "delete_action": {"plan"}}
			o["magpie_bindings"] = []string{"extra"}
			if call(del, o)["goal_status"] != "blocked" {
				t.Fatal("accepted an unrelated companion")
			}
			delete(o, "magpie_bindings")
			p := call(del, o)
			id := str(p["operation_id"])
			if id == "" {
				t.Fatal(p)
			}
			query := options{"operation_id": {id}}
			apply := options{"operation_id": {id}, "delete_action": {"apply"}, "authorized_plan_sha256": {str(p["plan_sha256"])}, "clients_closed": {"true"}}
			status := call([]string{"operation", "status"}, query)
			if failure == "blocked-status" {
				if status["goal_status"] != "blocked" || call(del, apply)["goal_status"] != "blocked" || attempts != 0 || commits != 0 {
					t.Fatal("blocked child was treated as ready")
				}
				return
			}
			if status["goal_status"] != "ready" {
				t.Fatal("missing plan")
			}
			apply["pi_agent_dir"] = []string{root}
			if call(del, apply)["goal_status"] == "complete" || attempts != 0 {
				t.Fatal("unapproved option reached the provider")
			}
			delete(apply, "pi_agent_dir")
			stored, err := legacy.ReadPlan(str(p["plan_path"]))
			if err != nil {
				t.Fatal(err)
			}
			stored["native_plan"].(doc)["native_ids"] = []string{"B"}
			selection, err := jointSelection(o, "paseo")
			if err != nil {
				t.Fatal(err)
			}
			if validateProviderJoint(provider, selection, stored) == nil {
				t.Fatal("accepted different native IDs")
			}
			if failure == "independent-source" {
				if err := os.Mkdir(filepath.Join(os.Getenv("APPDATA"), "CindyDev"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			first := call(del, apply)
			again := call(del, apply)
			check := call([]string{"operation", "verify"}, query)
			if (failure == "verify" || failure == "empty-proof" || failure == "malformed-blockers") && check["batches"].([]doc)[0]["previously_completed"] != true {
				t.Fatal("lost original completion after failed verification", check)
			}
			if failure == "independent-source" {
				if attempts != 0 || commits != 0 {
					t.Fatal(first, again)
				}
				return
			}
			if attempts != 1 || first["modified"] != true || first["mutation_started"] != true || again["modified"] != true || again["mutation_started"] != true {
				t.Fatal(first, again)
			}
			if failure == "none" || failure == "after-commit" {
				if commits != 1 || again["goal_status"] != "complete" || check["goal_status"] != "complete" {
					t.Fatal(again, check)
				}
			} else if commits != 0 || first["goal_status"] != "unknown" || again["goal_status"] != "unknown" {
				t.Fatal(first, again)
			}
		})
	}
}
