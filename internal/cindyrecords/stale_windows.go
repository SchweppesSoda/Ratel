package cindyrecords

import (
	"crypto/rand"
	"encoding/hex"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/native"
)

const locationWriter = "ratel.cindy-stale-locations.v1"

func checkMissingLocations(f doc) error {
	proof, err := missingLocationProof(f)
	if err != nil || !sameCindy(f["native_absence"], proof) {
		return bad("cindy_orphan_native_absence_changed")
	}
	return nil
}

func verifyOrphan(n namespace, f doc) error {
	raw, err := readDatabaseImage(n.db, true)
	if err != nil || sum(raw) != f["original_sha256"] {
		return bad("cindy_orphan_live_database_changed")
	}
	if f["native_absence"] != nil {
		return checkMissingLocations(f)
	}
	return nil
}

func locationPlan(op, path string, selection options, f doc) (doc, error) {
	root := str(f["profile"])
	store := "storage-" + sum([]byte(root))[:16]
	actions, ok := f["actions"].([]any)
	if !ok || len(actions) != 1 || cindyObj(actions[0])["kind"] != locationFamily || f["native_absence"] == nil {
		return nil, bad("cindy_orphan_action_required")
	}
	aid := str(cindyObj(actions[0])["action_id"])
	batch := doc{"child_operation_id": op + "-1", "storage_id": store, "location": root, "action_ids": []string{aid}, "mutation_family": locationFamily, "action_count": 1}
	p := doc{"schema_version": "larj.operation-plan.v1", "document_type": "operation_plan", "operation_id": op, "writer": locationWriter, "plan_path": path, "selection": selection,
		"scope":    doc{"client": "cindy", "engines": []string{"codex"}, "record_ids": selection["record_id"], "native_delete": false},
		"frontend": f, "actions": actions, "approved_directory_metadata": f["approved_directory_metadata"], "child_batches": []doc{batch}, "storages": []doc{{"storage_id": store, "path": root}},
		"goal_status": "ready", "blockers": []doc{}, "counts": doc{"batch_count": 1, "action_count": 1, "location_count": len(selection["record_id"]), "blocked_count": 0}}
	h, err := legacy.PlanHash(p)
	p["plan_sha256"] = h
	return p, err
}

func locationSelection(o options) (options, error) {
	selection := options{}
	for _, key := range strings.Fields("client engine cindy_db cindy_root cindy_codex_home cindy_orphans") {
		selection[key] = o[key]
	}
	if !cindyAllowed(selection, orphanFields) {
		return nil, bad("cindy_orphan_ambiguous_scope")
	}
	selection["record_id"] = o["record_id"]
	_, err := orphanIDs(selection)
	return selection, err
}

// Stale locations have one frontend child and no native mutation batch.
// Keep the same admission, durable observation and original-ID recovery as
// the joint writer. Never synthesize a successful thread/delete response.
func LocationOperation(words []string, o options) (any, int, bool) {
	if len(words) == 0 {
		return nil, 0, false
	}
	cmd, verb := words[0], last(o, "delete_action")
	if cmd == "operation" && len(words) == 2 {
		verb = words[1]
	}
	op := last(o, "operation_id")
	planning := cmd == "delete" && last(o, "cindy_orphans") == "true" && len(o["codex_bin"]) == 0 && (verb == "plan" || verb == "run")
	if !planning && !(strings.HasPrefix(op, "cindy-locations-") && (cmd == "delete" && verb == "apply" || cmd == "operation" && (verb == "status" || verb == "verify"))) {
		return nil, 0, false
	}
	fail := func(err error) (any, int, bool) { return cindyFailure(cmd, verb, op, "", err, false, false) }
	if planning {
		opts := options{}
		for k, v := range o {
			if k != "record_id" {
				opts[k] = v
			}
		}
		if verb != "plan" || !cindyAllowed(opts, orphanFields+" delete_action") {
			return fail(bad("cindy_orphan_explicit_plan_required"))
		}
		selection, err := locationSelection(o)
		if err != nil {
			return fail(err)
		}
		f, _, err := orphanBefore(selection)
		if err != nil {
			return fail(err)
		}
		raw, err := legacy.CanonicalJSON(f)
		if err != nil {
			return fail(err)
		}
		decoded, err := hostfs.DecodeJSON(raw)
		if err != nil {
			return fail(err)
		}
		var nonce [12]byte
		if _, err = rand.Read(nonce[:]); err != nil {
			return fail(err)
		}
		op = "cindy-locations-" + hex.EncodeToString(nonce[:])
		path, err := legacy.PlanLocation(op, "")
		if err != nil {
			return fail(err)
		}
		p, err := locationPlan(op, path, selection, cindyObj(decoded))
		if err != nil {
			return fail(err)
		}
		if err = legacy.SavePlan(path, p); err != nil {
			return fail(err)
		}
		p["command"], p["subcommand"], p["goal_satisfied"] = cmd, verb, false
		return p, 0, true
	}
	allowed := "operation_id progress"
	if verb == "apply" {
		allowed += " delete_action authorized_plan_sha256 clients_closed"
	}
	if !cindyAllowed(o, allowed) {
		return fail(bad("cindy_orphan_unapproved_selection"))
	}
	path, err := legacy.PlanLocation(op, "")
	if err != nil {
		return fail(err)
	}
	p, err := legacy.ReadPlan(path)
	if err != nil {
		return fail(err)
	}
	selection, err := locationSelection(cindyParams(p))
	if err != nil {
		return fail(err)
	}
	f := cindyObj(p["frontend"])
	expected, err := locationPlan(op, path, selection, f)
	if err != nil || p["plan_sha256"] != expected["plan_sha256"] {
		return fail(bad("cindy_orphan_plan_changed"))
	}
	if verb == "apply" && (last(o, "authorized_plan_sha256") != p["plan_sha256"] || last(o, "clients_closed") != "true") {
		return fail(bad("cindy_orphan_hash_and_closure_required"))
	}
	closed := func() error { return native.CheckCindyWriters(last(selection, "cindy_codex_home")) }
	fact, err := cindyJointFront(verb, p, nil, closed)
	if fact == nil {
		return fail(err)
	}
	if err == nil && fact["goal_status"] == "ready" {
		if err = closed(); err != nil {
			fact["goal_status"] = "blocked"
		}
	}
	if err != nil {
		fact["blockers"] = []doc{{"blocker_code": "cindy_location_verification_required", "scope": "operation", "message": err.Error()}}
	} else if fact["blockers"] == nil {
		fact["blockers"] = []doc{}
	}
	batch := cindyCopy(soleCindy(p["child_batches"]))
	batch["status"], batch["modified"], batch["mutation_started"] = fact["goal_status"], fact["modified"], fact["mutation_started"]
	if batch["status"] == "ready" {
		batch["status"] = "pending"
	}
	if fact["previously_completed"] == true {
		batch["previously_completed"] = true
	}
	fact["schema_version"], fact["document_type"] = "larj.operation-result.v1", "operation_result"
	fact["batches"], fact["counts"], fact["plan_path"] = []doc{batch}, p["counts"], path
	fact["operation_id"], fact["plan_sha256"], fact["scope"] = op, p["plan_sha256"], p["scope"]
	fact["command"], fact["subcommand"] = cmd, verb
	fact["goal_satisfied"] = fact["goal_status"] == "complete" && err == nil
	if fact["goal_satisfied"] == true || verb == "status" && fact["goal_status"] == "ready" && err == nil {
		return fact, 0, true
	}
	return fact, 1, true
}
