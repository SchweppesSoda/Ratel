package legacy

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// Checkpoint records the irreversible-attempt marker before a native call,
// observed effects after it, and verified outcomes after a fresh check.
type Checkpoint func(actionID, stage string, modified bool) error

type BatchResult struct {
	Goal                   string
	Modified, ScanComplete bool
	Verified               []string
	Details                map[string]any
	Blockers               []map[string]any
}

type BatchJournal struct {
	Plan, State, Result, Receipt map[string]any
	Events                       []map[string]any
	Locked                       bool
}

// BoundTo is for journals already validated by LookupBatch. Only compaction
// can replace the original plan with its receipt as the approval anchor.
func (b BatchJournal) BoundTo(hash string) bool {
	anchor := b.Plan
	if anchor == nil {
		anchor = b.Receipt
	}
	return validSHA(hash) && anchor["plan_sha256"] == hash && (b.Receipt == nil || b.Receipt["plan_sha256"] == hash)
}

// MutationFacts accumulates observations for reporting and replay prevention.
// It cannot certify the outcome of an action or authorize a dependent write.
func (b BatchJournal) MutationFacts() (modified, started bool) {
	for _, m := range []doc{b.State, b.Result, b.Receipt} {
		modified = modified || m["modified"] == true
		started = started || m["mutation_started"] == true || m["attempted"] == true || m["mutation_attempted"] == true
	}
	for _, ev := range b.Events {
		modified, started = mutationEvent(ev, modified, started)
	}
	return
}

func mutationEvent(ev doc, modified, started bool) (bool, bool) {
	switch ev["event"] {
	case "mutation_started", "orca_runtime_startup":
		started = true
	case "mutation_observed":
		if ev["modified"] == true {
			modified, started = true, true
		}
	}
	return modified, started
}

// PreviouslyCompleted reports history, never the current postcondition.
// LookupBatch validates the journal binding. A later verification can replace
// result.json, but the terminal event for the original proof still survives.
func (b BatchJournal) PreviouslyCompleted() bool {
	if b.Receipt["previously_completed"] == true {
		return true
	}
	for _, d := range []doc{b.Result, b.Receipt} {
		if d["goal_status"] == "complete" && d["mutation_started"] == true && d["modified"] == true {
			return true
		}
	}
	if b.State["mutation_started"] == true && b.State["modified"] == true {
		for _, event := range b.Events {
			if has(text(event["event"]), "batch_finished", "operation_finished", "verification_finished") && event["goal_status"] == "complete" {
				return true
			}
		}
	}
	return false
}

// CommitRecorded accepts a matching action checkpoint or its compacted
// verification. The caller must bind the plan first and check the after-image.
func (b BatchJournal) CommitRecorded(action string) bool {
	if action == "" {
		return false
	}
	if b.Receipt == nil {
		return b.MutationObserved(action)
	}
	r := b.Receipt
	if r["goal_status"] != "complete" || r["modified"] != true || r["mutation_started"] != true {
		return false
	}
	for _, raw := range list(r["action_statuses"]) {
		if item := obj(raw); item["action_id"] == action && item["status"] == "verified" {
			return true
		}
	}
	return false
}

// MutationObserved requires the original action's commit checkpoint. Metadata
// can change on rollback even when no data was published.
func (b BatchJournal) MutationObserved(action string) bool {
	if b.State["mutation_started"] != true || b.State["modified"] != true {
		return false
	}
	for _, event := range b.Events {
		if event["event"] == "mutation_observed" && event["action_id"] == action && event["modified"] == true {
			return true
		}
	}
	return false
}

func approvedDirectoryClock(item doc) (json.Number, bool) {
	path := text(item["path"])
	want := list(item["identity"])
	st := hostfs.NewProbe().Inspect(path, "approved directory", "dir").Info
	if st == nil || len(want) != 2 {
		return "", false
	}
	id, ok := hostfs.Identity(path, st)
	if !ok || want[0] != json.Number(strconv.FormatUint(id.Device, 10)) || want[1] != json.Number(id.File) {
		return "", false
	}
	return json.Number(strconv.FormatInt(st.ModTime().UnixNano(), 10)), true
}

func directoryClockDrift(before doc, directories []any) bool {
	for _, item := range directories {
		dir := obj(item)
		n, ok := before[text(dir["path"])].(json.Number)
		if !ok {
			continue
		}
		if now, valid := approvedDirectoryClock(dir); valid && n != now {
			return true
		}
	}
	return false
}

// DirectoryClockChanged recovers positive evidence from a killed transaction
// only when the directory still has the approved physical identity.
func (b BatchJournal) DirectoryClockChanged(action string, metadata any) bool {
	if b.State["mutation_started"] != true || b.State["modified"] == true {
		return false
	}
	for _, event := range b.Events {
		if event["event"] != "mutation_started" || event["action_id"] != action {
			continue
		}
		if directoryClockDrift(obj(event["directory_write_times_ns"]), list(metadata)) {
			return true
		}
	}
	return false
}

func PlanHash(plan map[string]any) (string, error) { return digest(plan, "plan_sha256") }
func ReadPlan(path string) (map[string]any, error) {
	p, e := filepath.Abs(path)
	if e != nil {
		return nil, e
	}
	m, e := readDoc(p)
	if e != nil {
		return nil, e
	}
	if !hashOK(m, "plan_sha256") || !operationID(text(m["operation_id"])) {
		return nil, errors.New("untrusted operation plan hash or identity")
	}
	return m, nil
}
func PlanLocation(id, requested string) (string, error) {
	if !operationID(id) {
		return "", errors.New("invalid operation ID")
	}
	if requested != "" {
		p, e := filepath.Abs(requested)
		if e != nil {
			return "", e
		}
		if !local(p) {
			return "", errors.New("plan path must be local")
		}
		return p, nil
	}
	co, e := checkout()
	if e != nil {
		return "", e
	}
	return filepath.Join(co, ".agent-manager-state", "plans", id+".json"), nil
}
func BatchPlanLocation(root, id string) (string, error) {
	if !operationID(id) {
		return "", errors.New("invalid operation ID")
	}
	s, e := locate(root)
	if e != nil {
		return "", e
	}
	return filepath.Join(s.operations, id, "plan.json"), nil
}
func mkdirPlain(path string) error {
	if e := dirPath(filepath.Dir(path)); e != nil {
		return e
	}
	if e := os.Mkdir(path, 0700); e != nil && !errors.Is(e, fs.ErrExist) {
		return e
	}
	if e := dirPath(path); e != nil {
		return e
	}
	return syncDir(filepath.Dir(path))
}

// Atomic publication never follows a destination link. Immutable documents
// use an OS no-overwrite operation even when two users choose the same path.
func journalWrite(path string, value doc, replace bool) error {
	parent := filepath.Dir(path)
	if e := dirPath(parent); e != nil {
		return e
	}
	raw, e := canonical(value)
	if e != nil {
		return e
	}
	raw = append(raw, '\n')
	if !replace {
		return publish(path, raw)
	}
	release, e := hostfs.FenceDirectory(parent)
	if e != nil {
		return e
	}
	defer release()
	root, e := os.OpenRoot(parent)
	if e != nil {
		return e
	}
	defer root.Close()
	if _, e = readFile(path); e != nil {
		return e
	}
	name := filepath.Base(path)
	original, e := root.Lstat(name)
	if e != nil || !original.Mode().IsRegular() || reparse(original) {
		return errors.New("journal destination changed")
	}
	var nonce [16]byte
	if _, e = rand.Read(nonce[:]); e != nil {
		return e
	}
	tmp := fmt.Sprintf(".ratel-transaction-%x", nonce)
	f, e := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	st, e := f.Stat()
	if e != nil {
		f.Close()
		return e
	}
	ours := func(candidate string, before os.FileInfo) bool {
		now, err := root.Lstat(candidate)
		return err == nil && !reparse(now) && os.SameFile(now, before)
	}
	defer func() {
		if ours(tmp, st) {
			root.Remove(tmp)
		}
	}()
	if _, e = f.Write(raw); e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	if !ours(name, original) || !ours(tmp, st) {
		return errors.New("journal namespace changed during publication")
	}
	if e = replaceJournal(root, parent, tmp, name); e != nil {
		return e
	}
	published, e := readFile(path)
	if e != nil || !ours(name, st) || !bytes.Equal(published, raw) {
		return errors.New("journal replacement is unverified")
	}
	return syncDir(parent)
}
func SavePlan(path string, plan map[string]any) error {
	if !operationID(text(plan["operation_id"])) || !hashOK(plan, "plan_sha256") {
		return errors.New("untrusted plan identity or hash")
	}
	dst, e := filepath.Abs(path)
	if e != nil {
		return e
	}
	if !local(dst) {
		return errors.New("plan destination must be local")
	}
	// Only implicit manager directories are created. An explicit destination
	// remains under its caller's existing, independently verified directory.
	co, e := checkout()
	if e != nil {
		return e
	}
	base := filepath.Join(co, ".agent-manager-state")
	if filepath.Dir(dst) == filepath.Join(base, "plans") {
		if e = mkdirPlain(base); e != nil {
			return e
		}
		if e = mkdirPlain(filepath.Dir(dst)); e != nil {
			return e
		}
	}
	return journalWrite(dst, plan, false)
}
func (s store) withMutationGate(fn func() error) error { return s.withMutationGateIndex(false, fn) }
func (s store) withMutationGateIndex(requireIndex bool, fn func() error) error {
	if e := s.checkDomains(); e != nil {
		return e
	}
	if e := mkdirPlain(s.base); e != nil {
		return e
	}
	for _, p := range []string{filepath.Dir(s.control), s.control, s.operations} {
		if e := mkdirPlain(p); e != nil {
			return e
		}
	}
	lock := filepath.Join(s.operations, ".mutation.lock")
	f, e := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if e == nil {
		if e = f.Sync(); e != nil {
			f.Close()
			return e
		}
		if e = f.Close(); e != nil {
			return e
		}
		if e = syncDir(s.operations); e != nil {
			return e
		}
	} else if !errors.Is(e, fs.ErrExist) {
		return e
	}
	return withLock(lock, true, func() error {
		if e := s.checkDomains(); e != nil {
			return e
		}
		binding := filepath.Join(filepath.Dir(s.control), "store.json")
		if ok, e := existing(binding); e != nil {
			return e
		} else if !ok {
			// A partial creation has no records to adopt. Existing operations
			// need their original binding before this process may touch them.
			ents, e := os.ReadDir(s.operations)
			if e != nil {
				return e
			}
			if len(ents) != 1 || ents[0].Name() != ".mutation.lock" {
				return errors.New("existing operation data has no owner binding")
			}
			if e = journalWrite(binding, doc{"schema_version": "lam.state-store.v1", "root": s.root}, false); e != nil {
				return e
			}
		}
		if e := s.checkBinding(); e != nil {
			return e
		}
		return s.withIndexGate(requireIndex, fn)
	})
}
func (j *journal) public() BatchJournal {
	return BatchJournal{j.plan, j.state, j.result, j.receipt, j.events, j.locked}
}
func (s store) loadBatch(id string) (*journal, error) {
	j, e := s.snapshot(id)
	if e != nil {
		return nil, e
	}
	if e = j.parse(); e != nil {
		return nil, e
	}
	return j, nil
}
func LookupBatch(root, id string) (BatchJournal, error) {
	var result BatchJournal
	if !operationID(id) {
		return result, errors.New("invalid operation ID")
	}
	s, e := locate(root)
	if e != nil {
		return result, e
	}
	e = s.locked(func(held bool) error {
		if !held {
			return fs.ErrNotExist
		}
		j, e := s.loadBatch(id)
		if e != nil {
			return e
		}
		result = j.public()
		return nil
	})
	return result, e
}
func (s store) accepted(plan doc) (*journal, error) {
	// Decode once to get the same number and slice representations as the
	// original language, including when callers built the plan in Go.
	b, e := canonical(plan)
	if e != nil {
		return nil, e
	}
	x, e := decode(b)
	if e != nil {
		return nil, e
	}
	p := obj(x)
	id := text(p["operation_id"])
	if !operationID(id) {
		return nil, errors.New("invalid operation ID")
	}
	j := &journal{id: id, root: s.root, dir: filepath.Join(s.operations, id), plan: p}
	if e = j.validatePlan(); e != nil {
		return nil, e
	}
	ok, e := existing(j.dir)
	if e != nil {
		return nil, e
	}
	if ok {
		j, e = s.loadBatch(id)
		if e != nil {
			return nil, e
		}
		existing := j.plan
		if existing == nil {
			existing = j.receipt
		}
		if text(existing["plan_sha256"]) != text(p["plan_sha256"]) {
			return nil, errors.New("operation ID is bound to a different frozen plan")
		}
		return j, nil
	}
	if e = os.Mkdir(j.dir, 0700); e != nil {
		return nil, e
	}
	if e = syncDir(s.operations); e != nil {
		return nil, e
	}
	if e = journalWrite(filepath.Join(j.dir, "plan.json"), p, false); e != nil {
		return nil, e
	}
	j.state = doc{"schema_version": "larj.agent-state.v1", "operation_id": id, "plan_sha256": p["plan_sha256"], "phase": "preflight",
		"goal_status": "unknown", "goal_satisfied": false, "mutation_started": false, "modified": false, "current_action_state": "not_started", "current_action_ids": []string{}, "next_event_sequence": 1}
	if e = journalWrite(filepath.Join(j.dir, "state.json"), j.state, false); e != nil {
		return nil, e
	}
	if e = j.appendCheckpoint("plan_accepted", nil); e != nil {
		return nil, e
	}
	return s.loadBatch(id)
}
func AcceptBatch(root string, plan map[string]any) error {
	s, e := locate(root)
	if e != nil {
		return e
	}
	return s.withMutationGate(func() error { _, e := s.accepted(plan); return e })
}
func timeNow() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000000-07:00") }
func (j *journal) checkpointEvent(kind string, attrs doc) doc {
	event := doc{"sequence": len(j.events) + 1, "recorded_at": timeNow(), "event": kind, "operation_id": j.id, "plan_sha256": j.plan["plan_sha256"]}
	for k, v := range attrs {
		event[k] = v
	}
	if len(j.events) == 0 && nonempty(j.plan["parent_operation_id"]) {
		event["parent_operation_id"] = j.plan["parent_operation_id"]
	}
	return event
}
func (j *journal) recordCheckpoint(event doc) {
	j.events = append(j.events, event)
	j.state["next_event_sequence"] = len(j.events) + 1
	j.state["updated_at"] = timeNow()
}
func (j *journal) appendCheckpoint(kind string, attrs doc) error {
	event := j.checkpointEvent(kind, attrs)
	raw, e := canonical(event)
	if e != nil {
		return e
	}
	path := filepath.Join(j.dir, "events.jsonl")
	var f *os.File
	if len(j.events) == 0 {
		f, e = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	} else {
		f, e = checkedFile(path, os.O_WRONLY|os.O_APPEND)
	}
	if e != nil {
		return e
	}
	if _, e = f.Write(append(raw, '\n')); e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	if len(j.events) == 0 {
		if e = syncDir(j.dir); e != nil {
			return e
		}
	}
	j.recordCheckpoint(event)
	return journalWrite(filepath.Join(j.dir, "state.json"), j.state, true)
}
func actionsOf(p doc) (map[string]bool, error) {
	actions := list(p["actions"])
	if p["schema_version"] == "larj.agent-plan.v1" {
		actions = list(obj(p["authorization"])["root_actions"])
	}
	ids := map[string]bool{}
	for _, a := range actions {
		id := text(obj(a)["action_id"])
		if id == "" || ids[id] {
			return nil, errors.New("frozen action identity is missing or duplicated")
		}
		ids[id] = true
	}
	if len(ids) == 0 {
		return nil, errors.New("native batch has no approved actions")
	}
	return ids, nil
}
func (s store) admit(id string) error {
	ents, e := os.ReadDir(s.operations)
	if e != nil {
		return e
	}
	for _, ent := range ents {
		if ent.Name() == ".mutation.lock" || ent.Name() == id {
			continue
		}
		j, e := s.loadBatch(ent.Name())
		if e != nil {
			return fmt.Errorf("untrusted sibling %s: %w", ent.Name(), e)
		}
		if j.locked {
			return fmt.Errorf("sibling apply lock remains: %s", j.id)
		}
		if j.receipt != nil || j.terminal() {
			continue
		}
		modified, started := j.facts()
		if j.state != nil && len(j.events) > 0 && !modified && !started && j.state["current_action_state"] == "not_started" &&
			(j.state["phase"] == "preflight" || j.state["phase"] == "blocked" && j.state["goal_status"] == "blocked") {
			continue
		}
		return fmt.Errorf("an unresolved sibling occupies this store: %s", j.id)
	}
	return nil
}
func (j *journal) finishBatch(r BatchResult, verb string, ids map[string]bool, persist func(*journal, string, doc) error) (doc, error) {
	if !has(r.Goal, "complete", "completed_with_residuals", "blocked", "unknown") {
		return nil, errors.New("invalid native batch result")
	}
	observed := map[string]bool{}
	for _, v := range r.Verified {
		if !ids[v] || observed[v] {
			return nil, errors.New("verification differs from the approved native action set")
		}
		observed[v] = true
	}
	if r.Goal == "complete" && (!r.ScanComplete || len(observed) != len(ids) || len(r.Blockers) > 0 || len(list(obj(j.plan["authorization"])["blockers"])) > 0) {
		return nil, errors.New("completion lacks a successful full-store and exact-action check")
	}
	modified, started := j.facts()
	if r.Modified && !started {
		return nil, errors.New("native mutation was reported without a durable attempt gate")
	}
	modified = modified || r.Modified
	phase := "finished"
	if r.Goal == "blocked" {
		phase = "blocked"
	} else if r.Goal == "unknown" {
		phase = "recovery_required"
	}
	result := copyDoc(r.Details)
	if result["counts"] == nil {
		result["counts"] = doc{"action_count": len(ids), "batch_count": 1}
	}
	if result["subcommand"] == nil {
		result["subcommand"] = verb
	}
	if r.Verified == nil {
		r.Verified = []string{}
	}
	sort.Strings(r.Verified)
	if r.Blockers == nil {
		r.Blockers = []doc{}
	}
	for k, v := range (doc{"schema_version": "larj.agent-result.v1", "document_type": "operation_result", "command": "agent", "mode": "agent", "phase": phase, "operation_id": j.id, "plan_sha256": j.plan["plan_sha256"],
		"goal_status": r.Goal, "goal_satisfied": r.Goal == "complete", "mutation_started": started, "modified": modified, "blockers": r.Blockers,
		"verification": doc{"all_satisfied": r.Goal == "complete", "verified_action_ids": r.Verified}, "final_scope_verification": doc{"all_satisfied": r.Goal == "complete", "scan_complete": r.ScanComplete}}) {
		result[k] = v
	}
	if j.plan["writer"] == "client-artifact-maintenance" {
		delete(result["final_scope_verification"].(doc), "scan_complete")
	}
	j.state["goal_status"], j.state["goal_satisfied"], j.state["modified"], j.state["phase"] = r.Goal, r.Goal == "complete", modified, phase
	if r.Goal == "complete" {
		j.state["current_action_state"] = "verified"
	}
	event := "operation_finished"
	if verb == "verify" {
		event = "verification_finished"
	}
	if e := persist(j, event, doc{"goal_status": r.Goal}); e != nil {
		return nil, e
	}
	name := filepath.Join(j.dir, "result.json")
	ok, e := existing(name)
	if e != nil {
		return nil, e
	}
	if e = journalWrite(name, result, ok); e != nil {
		return nil, e
	}
	j.result = result
	return result, nil
}
func gatePlan(root string, plan doc, fn func(store, *journal) (doc, error)) (doc, error) {
	s, e := locate(root)
	if e != nil {
		return nil, e
	}
	var result doc
	e = s.withMutationGateIndex(obj(plan["authorization"])["mutation_kind"] == "repair_legacy_index", func() error {
		j, e := s.accepted(plan)
		if e != nil {
			return e
		}
		if j.locked {
			return errors.New("an existing apply.lock must be preserved; read status/verify")
		}
		if j.receipt != nil {
			result = j.receipt
			return nil
		}
		if j.state == nil || len(j.events) == 0 {
			return errors.New("batch has an incomplete initial checkpoint")
		}
		result, e = fn(s, j)
		return e
	})
	return result, e
}

// ExecuteBatch admits an authenticated, single-root frozen plan. Pending
// journals can start once, and an interrupted or terminal attempt never
// invokes the mutation callback a second time.
func ExecuteBatch(root string, plan map[string]any, execute func(Checkpoint) (BatchResult, error)) (map[string]any, error) {
	return executeBatch(root, plan, execute, (*journal).appendCheckpoint)
}

func executeBatch(root string, plan doc, execute func(Checkpoint) (BatchResult, error), persist func(*journal, string, doc) error) (doc, error) {
	if execute == nil {
		return nil, errors.New("missing native batch executor")
	}
	return gatePlan(root, plan, func(s store, j *journal) (doc, error) {
		ids, e := actionsOf(j.plan)
		if e != nil {
			return nil, e
		}
		modified, started := j.facts()
		retry := !modified && !started && j.state["phase"] == "blocked" && j.state["goal_status"] == "blocked" && j.state["current_action_state"] == "not_started"
		if j.result != nil && !retry {
			return j.result, nil
		}
		if modified || started || !retry && j.state["phase"] != "preflight" || j.state["current_action_state"] != "not_started" {
			return nil, errors.New("batch has an unresolved durable attempt; verify before another plan")
		}
		if len(list(obj(j.plan["authorization"])["blockers"])) > 0 {
			return nil, errors.New("the approved plan has blockers")
		}
		if e = s.admit(j.id); e != nil {
			return nil, e
		}
		lock := filepath.Join(j.dir, "apply.lock")
		if e = journalWrite(lock, doc{"pid": os.Getpid(), "created_at": timeNow()}, false); e != nil {
			return nil, e
		}
		held, e := checkedFile(lock, os.O_RDONLY)
		if e != nil {
			return nil, e
		}
		defer held.Close()
		opened, e := held.Stat()
		if e != nil {
			return nil, e
		}
		// The physical gate and original apply.lock remain held through
		// persistent result publication. A crashed process leaves the marker.
		if retry {
			// Only the earlier, proven pre-dispatch rejection is superseded.
			// Retain its blockers in the append-only event history.
			previous := j.result
			if previous != nil {
				path := filepath.Join(j.dir, "result.json")
				if _, e = readFile(path); e != nil {
					return nil, e
				}
				if e = os.Remove(path); e != nil {
					return nil, e
				}
				if e = syncDir(j.dir); e != nil {
					return nil, e
				}
				j.result = nil
			}
			j.state["phase"], j.state["goal_status"] = "preflight", "unknown"
			if e = persist(j, "preflight_retried", doc{"previous_goal_status": "blocked", "previous_blockers": previous["blockers"]}); e != nil {
				return nil, e
			}
		}
		actionStarted := map[string]bool{}
		var checkpointErr error
		mark := func(aid, stage string, change bool) error {
			if checkpointErr != nil {
				return checkpointErr
			}
			if !ids[aid] || !has(stage, "mutation_started", "mutation_observed", "verified") {
				return errors.New("invalid native checkpoint")
			}
			if stage == "mutation_started" {
				if actionStarted[aid] || change {
					return errors.New("invalid or repeated native dispatch marker")
				}
				actionStarted[aid] = true
				j.state["mutation_started"] = true
			}
			if !actionStarted[aid] && (change || stage == "mutation_observed") {
				return errors.New("mutation has no prior action checkpoint")
			}
			if change {
				j.state["modified"] = true
			}
			j.state["current_action_ids"] = []string{aid}
			j.state["current_action_state"] = stage
			j.state["phase"] = "executing"
			checkpointErr = persist(j, stage, doc{"action_id": aid, "modified": j.state["modified"]})
			return checkpointErr
		}
		r, runErr := execute(mark)
		// A failed durable write leaves the original lock for recovery.
		// In-memory flags alone cannot attest to a transaction's outcome.
		if checkpointErr != nil {
			return nil, checkpointErr
		}
		if runErr != nil {
			r.Goal = "blocked"
			if j.state["mutation_started"] == true {
				r.Goal = "unknown"
			}
			r.Blockers = append(r.Blockers, blocker("native_batch_failed", "operation", runErr.Error()))
		}
		result, e := j.finishBatch(r, "apply", ids, persist)
		if e != nil {
			return nil, e
		}
		if e = sameOpened(lock, held); e != nil {
			return result, e
		}
		if e = held.Close(); e != nil {
			return result, e
		}
		after, e := os.Lstat(lock)
		if e != nil || !os.SameFile(opened, after) {
			return result, errors.New("apply.lock identity changed")
		}
		if e = os.Remove(lock); e != nil {
			return result, e
		}
		return result, syncDir(j.dir)
	})
}

// VerifyBatch can publish fresh observations for a previously accepted
// batch but never creates a journal, clears apply.lock, or calls a writer.
func VerifyBatch(root string, plan map[string]any, verify func(BatchJournal) (BatchResult, error)) (map[string]any, error) {
	if verify == nil {
		return nil, errors.New("missing native batch verifier")
	}
	s, e := locate(root)
	if e != nil {
		return nil, e
	}
	id := text(plan["operation_id"])
	if !operationID(id) || !hashOK(plan, "plan_sha256") {
		return nil, errors.New("untrusted native verify plan")
	}
	var result doc
	e = s.locked(func(held bool) error {
		if !held {
			return fs.ErrNotExist
		}
		j, e := s.loadBatch(id)
		if e != nil {
			return e
		}
		if !j.public().BoundTo(text(plan["plan_sha256"])) {
			return errors.New("verify approval differs from immutable journal")
		}
		if j.locked {
			return errors.New("existing apply.lock leaves outcome unknown")
		}
		if j.receipt != nil {
			result = j.receipt
			return nil
		}
		if j.state == nil || len(j.events) == 0 {
			return errors.New("missing initial native checkpoint")
		}
		ids, e := actionsOf(j.plan)
		if e != nil {
			return e
		}
		r, err := verify(j.public())
		if err != nil {
			r.Goal = "blocked"
			if j.state["mutation_started"] == true {
				r.Goal = "unknown"
			}
			r.Blockers = append(r.Blockers, blocker("verification_failed", "operation", err.Error()))
		}
		result, e = j.finishBatch(r, "verify", ids, (*journal).appendCheckpoint)
		return e
	})
	return result, e
}
