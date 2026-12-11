package frontrecords

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

const buddyOfflineSchema = "ratel.workbuddy-offline.v1"

func buddyActionID(p doc) string {
	return "workbuddy:" + text(p["operation_id"])
}

func (s *buddyScope) batches(id string) []doc {
	batches := make([]doc, 0, len(s.roots))
	for i, root := range s.roots {
		family := s.family
		if len(s.ids[root]) == 0 {
			family = "protect_workbuddy_restore_source"
		}
		batches = append(batches, doc{"operation_id": id + "-" + strconv.Itoa(i+1), "writer": "workbuddy_offline",
			"root": root, "record_ids": stringList(s.ids[root]), "mutation_family": family, "storage_id": "storage-" + sha([]byte(root))[:16]})
	}
	return batches
}

func buddyChildren(p doc, s *buddyScope) ([]doc, error) {
	batches := s.batches(text(p["operation_id"]))
	if !sameJSON(batches, p["child_batches"]) {
		return nil, errors.New("workbuddy_child_scope_mismatch")
	}
	var plans []doc
	for _, batch := range batches {
		ch := doc{"schema_version": "larj.child-operation-plan.v1", "operation_id": batch["operation_id"],
			"mutation_family": batch["mutation_family"], "writer": "workbuddy_offline", "scope": p["scope"],
			"target":                      doc{"codex_home": batch["root"], "storage_id": batch["storage_id"]},
			"actions":                     []doc{{"kind": batch["mutation_family"], "action_id": buddyActionID(p), "parent_sha256": p["plan_sha256"], "record_ids": batch["record_ids"]}},
			"approved_directory_metadata": p["approved_directory_metadata"], "authorization": doc{"blockers": []doc{}}}
		h, err := legacy.PlanHash(ch)
		if err != nil {
			return nil, err
		}
		ch["plan_sha256"] = h
		plans = append(plans, ch)
	}
	return plans, nil
}

func buddyPlan(o options) (any, int, bool) {
	verb := last(o, "delete_action")
	if os.Getenv("WORKBUDDY_CONFIG_DIR") == "" {
		return deletePreview(o)
	}
	fail := func(err error) (any, int, bool) {
		return offlineResult(verb, doc{"scope": doc{"client": "workbuddy"}}, "blocked", false, false, err.Error())
	}
	if verb == "run" && (last(o, "clients_closed") != "true" || last(o, "yes") != "true") {
		return fail(errors.New("workbuddy_run_requires_yes_and_closed_clients"))
	}
	allowed := strings.Fields("client workbuddy_root record_id thread_id project all_projects engine platform operation_id out delete_action json format progress clients_closed yes timeout verify_timeout")
	for k, vs := range o {
		if !slices.Contains(allowed, k) || len(vs) > 1 && !slices.Contains([]string{"workbuddy_root", "record_id", "thread_id", "project"}, k) {
			return fail(errors.New("workbuddy_unsupported_selector"))
		}
	}
	if len(o["engine"]) > 0 && last(o, "engine") != "workbuddy" {
		return fail(errors.New("workbuddy_engine_mismatch"))
	}
	roots, err := profiles("workbuddy", o)
	if err != nil {
		return fail(err)
	}
	if _, err = buddyLauncher(roots); err != nil {
		return deletePreviewWithOfflineReason(o, err.Error())
	}
	s, err := buddySelection(o, roots)
	if err != nil {
		return deletePreviewWithOfflineReason(o, err.Error())
	}
	d, err := buddyDraftFor(s, false)
	if err != nil {
		return deletePreviewWithOfflineReason(o, err.Error())
	}
	id := last(o, "operation_id")
	if id == "" {
		var nonce [12]byte
		if _, err = rand.Read(nonce[:]); err != nil {
			return fail(err)
		}
		id = "workbuddy-offline-" + hex.EncodeToString(nonce[:])
	}
	path, err := legacy.PlanLocation(id, last(o, "out"))
	if err != nil {
		return fail(err)
	}
	canonical, err := legacy.PlanLocation(id, "")
	if err != nil {
		return fail(err)
	}
	protected := append(slices.Clone(roots), d.launcher["candidate_paths"].([]string)...)
	protected = append(protected, d.launcher["absent_paths"].([]string)...)
	for _, root := range protected {
		if !outsideRoot(canonical, root) || !outsideRoot(path, root) {
			return fail(errors.New("workbuddy_plan_overlaps_store"))
		}
	}
	var actions []doc
	for _, root := range roots {
		for _, sid := range s.ids[root] {
			actions = append(actions, doc{"action_id": buddyHash([]string{root, sid, s.family}), "kind": s.family, "root": root, "record_id": sid, "user_id": s.owners[sid]})
		}
	}
	p := doc{"schema_version": buddyOfflineSchema, "document_type": "operation_plan", "command": "delete", "subcommand": "plan",
		"operation_id": id, "plan_path": path, "scope": s.describe(), "actions": actions, "counts": doc{"action_count": len(actions), "batch_count": len(roots)},
		"child_batches": s.batches(id),
		"proof":         d.proof(), "approved_directory_metadata": d.approvedDirectories(), "goal_status": "ready", "goal_satisfied": false,
		"modified": false, "mutation_started": false, "blockers": []doc{}}
	h, err := legacy.PlanHash(p)
	if err != nil {
		return fail(err)
	}
	p["plan_sha256"] = h
	children, err := buddyChildren(p, s)
	if err != nil {
		return fail(err)
	}
	if _, err = buddyBefore(p, s); err != nil {
		return fail(err)
	}
	for i := 1; i < len(children); i++ {
		if err = legacy.AcceptBatch(roots[i], children[i]); err != nil {
			return fail(err)
		}
	}
	if err = publishOfflinePlan(canonical, path, roots[0], p, children[0]); err != nil {
		return fail(err)
	}
	if verb == "plan" {
		return p, 0, true
	}
	stored, err := legacy.ReadPlan(canonical)
	if err != nil || !sameJSON(p, stored) {
		return fail(errors.New("workbuddy_original_plan_changed"))
	}
	return buddyOperate("run", stored, canonical, options{"operation_id": {id}, "clients_closed": {"true"}, "authorized_plan_sha256": {h}})
}

func buddyStrings(v any) []string {
	var out []string
	for _, entry := range array(v) {
		out = append(out, text(entry))
	}
	return out
}

func buddyFrozen(p doc) (*buddyScope, error) {
	scope := obj(p["scope"])
	s := &buddyScope{roots: buddyStrings(scope["profile_roots"]), family: text(scope["mutation_family"]), ids: map[string][]string{}, owners: map[string]string{}}
	invalid := errors.New("workbuddy_frozen_scope_invalid")
	if len(s.roots) == 0 || len(s.roots) > 5 || s.family != buddySession && s.family != buddyPin || len(array(p["approved_directory_metadata"])) == 0 {
		return nil, invalid
	}
	for _, root := range s.roots {
		if hostfs.Local(root) == "" || filepath.Clean(root) != root {
			return nil, invalid
		}
	}
	for id, owner := range obj(scope["owners"]) {
		if !buddyUUID.MatchString(id) || !buddyUUID.MatchString(text(owner)) {
			return nil, invalid
		}
		s.owners[id] = text(owner)
	}
	for root, raw := range obj(scope["selected_by_profile"]) {
		if !slices.Contains(s.roots, root) {
			return nil, invalid
		}
		for _, id := range buddyStrings(raw) {
			if s.owners[id] == "" || slices.Contains(s.ids[root], id) {
				return nil, invalid
			}
			s.ids[root] = append(s.ids[root], id)
		}
	}
	if len(s.owners) == 0 || len(s.owners) > 256 || len(s.ids[s.roots[0]]) != len(s.owners) || !sameJSON(scope, s.describe()) {
		return nil, invalid
	}
	return s, nil
}

func (s *buddyScope) matchesRecords(ids []string) bool {
	if len(ids) == 0 {
		return true
	}
	if len(s.roots) == 1 && slices.Equal(ids, sorted(s.owners)) {
		return true
	}
	var keys []string
	for _, root := range s.roots {
		for _, sid := range s.ids[root] {
			t := target{root: root, id: sid, kind: "workbuddy_session"}
			keys = append(keys, t.key("workbuddy"))
		}
	}
	return slices.Equal(ids, keys)
}

func buddyRequest(verb, path, canonical string, p doc, o options, s *buddyScope) error {
	input, err := filepath.Abs(path)
	if err != nil || !strings.EqualFold(input, canonical) && !strings.EqualFold(input, text(p["plan_path"])) {
		return errors.New("workbuddy_plan_location_changed")
	}
	if asked := last(o, "operation_id"); asked != p["operation_id"] {
		return errors.New("workbuddy_operation_id_required_or_mismatch")
	}
	allowed := strings.Fields("operation_id plan authorized_plan_sha256 clients_closed yes delete_action progress format json timeout verify_timeout client workbuddy_root record_id engine")
	for k, vs := range o {
		if !slices.Contains(allowed, k) || len(vs) > 1 && k != "workbuddy_root" && k != "record_id" {
			return errors.New("workbuddy_recovery_selector_unqualified")
		}
	}
	if len(o["client"]) != 0 && last(o, "client") != "workbuddy" || len(o["engine"]) != 0 && last(o, "engine") != "workbuddy" ||
		len(o["workbuddy_root"]) != 0 && !slices.Equal(o["workbuddy_root"], s.roots) ||
		!s.matchesRecords(o["record_id"]) {
		return errors.New("workbuddy_frozen_scope_mismatch")
	}
	if (verb == "apply" || verb == "run") && (last(o, "authorized_plan_sha256") != p["plan_sha256"] || last(o, "clients_closed") != "true") {
		return errors.New("workbuddy_approval_hash_and_closed_clients_required")
	}
	return nil
}

func buddyOperate(verb string, p doc, path string, o options) (any, int, bool) {
	id := text(p["operation_id"])
	var modified, started, committed, locked, trusted bool
	completed := []string{}
	result := func(goal string, err error) (any, int, bool) {
		reason := ""
		if err != nil {
			reason = err.Error()
		}
		v, code, handled := offlineResult(verb, p, goal, modified, started, reason)
		out := v.(doc)
		out["remote_delete"] = false
		out["completed_batch_ids"] = completed
		out["deleted_session_ids"], out["removed_ui_only_ids"] = []string{}, []string{}
		if committed {
			key := "deleted_session_ids"
			if obj(p["scope"])["mutation_family"] == buddyPin {
				key = "removed_ui_only_ids"
			}
			out[key] = obj(p["scope"])["record_ids"]
		}
		return out, code, handled
	}
	canonical, err := legacy.PlanLocation(id, "")
	if err != nil {
		return result("blocked", err)
	}
	stored, err := legacy.ReadPlan(canonical)
	if err != nil || !sameJSON(stored, p) {
		return result("blocked", errors.New("workbuddy_original_plan_changed"))
	}
	s, err := buddyFrozen(p)
	if err != nil {
		return result("blocked", err)
	}
	children, err := buddyChildren(p, s)
	if err != nil {
		return result("blocked", err)
	}
	var j legacy.BatchJournal
	load := func() error {
		var issue error
		trusted, locked = true, false
		completed = []string{}
		proof, pe := offlineCommitted(p)
		modified, started = modified || proof, started || proof
		for i, ch := range children {
			root, cid := s.roots[i], text(ch["operation_id"])
			entry, e := legacy.LookupBatch(root, cid)
			if e != nil {
				m, b := legacy.WorkBuddyAttemptFacts(root, cid, text(ch["plan_sha256"]))
				modified, started = modified || m, started || b
				issue = e
				continue
			}
			if entry.Plan["plan_sha256"] != ch["plan_sha256"] && entry.Receipt["plan_sha256"] != ch["plan_sha256"] {
				issue = errors.New("workbuddy_immutable_child_changed")
				continue
			}
			if i == 0 {
				j = entry
			}
			locked = locked || entry.Locked
			trusted = trusted && (entry.Result["goal_status"] == "complete" || entry.Receipt["goal_status"] == "complete")
			for _, part := range []doc{entry.State, entry.Result, entry.Receipt} {
				modified = modified || part["modified"] == true
				started = started || part["mutation_started"] == true
			}
			if entry.Locked && entry.State["phase"] == "executing" && entry.DirectoryClockChanged(buddyActionID(p), p["approved_directory_metadata"]) {
				modified = true
			}
			if entry.MutationObserved(buddyActionID(p)) || entry.Receipt["goal_status"] == "complete" && entry.Receipt["modified"] == true && entry.Receipt["mutation_started"] == true {
				completed = append(completed, cid)
			}
		}
		committed = len(completed) == len(children)
		if issue != nil {
			// The receipt pair and all observed checkpoints were written in
			// the same transaction. Preserve the historical batch IDs even
			// if a store is now offline. A fresh check still returns unknown.
			if proof && pe == nil {
				completed = completed[:0]
				for _, ch := range children {
					completed = append(completed, text(ch["operation_id"]))
				}
			}
			return issue
		}
		if pe != nil {
			return pe
		}
		if proof != committed || !committed && len(completed) > 0 {
			return errors.New("workbuddy_commit_journal_incomplete")
		}
		return nil
	}
	if err = load(); err != nil {
		return result("unknown", err)
	}
	if err = buddyRequest(verb, path, canonical, p, o, s); err != nil {
		return result("blocked", err)
	}
	// An accepted fallback profile cannot identify the launcher's independent
	// roaming directory. Keep historical receipts, without inferring a new scope.
	if text(obj(obj(p["proof"])["launcher"])["legacy_history_database"]) == "" &&
		(verb != "status" || !committed || !trusted) {
		return result("unknown", errors.New("workbuddy_original_legacy_history_location_unbound"))
	}
	if (verb == "apply" || verb == "run") && !modified && !started && !locked {
		tx, e := hostfs.StartFileTransaction()
		if e != nil {
			return result("blocked", e)
		}
		defer tx.Close()
		e = legacy.ExecuteWorkBuddyGroup(children, tx, func(mark legacy.Checkpoint) (legacy.BatchResult, error) {
			return buddyWrite(p, s, tx, mark)
		})
		if err = load(); err != nil {
			return result("unknown", err)
		}
		if e != nil {
			if !modified && !started && !locked {
				return result("blocked", e)
			}
			return result("unknown", e)
		}
	}
	if committed {
		if !trusted || verb != "status" {
			if err = buddyAfter(p, s, trusted); err != nil {
				return result("unknown", err)
			}
		}
		return result("complete", nil)
	}
	if modified || started || locked {
		for _, block := range rowsOfBuddy(j.Result["blockers"]) {
			return result("unknown", errors.New(text(block["message"])))
		}
		return result("unknown", errors.New("workbuddy_unresolved_attempt"))
	}
	if j.Result["goal_status"] == "blocked" {
		for _, block := range rowsOfBuddy(j.Result["blockers"]) {
			return result("blocked", errors.New(text(block["message"])))
		}
		return result("blocked", errors.New("workbuddy_preflight_failed"))
	}
	if _, err = buddyBefore(p, s); err != nil {
		return result("unknown", err)
	}
	return result("ready", nil)
}
