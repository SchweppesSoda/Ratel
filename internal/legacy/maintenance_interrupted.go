package legacy

import (
	"bytes"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// LookupMaintenanceBatch also recognizes the crash interval between the
// append+sync of a single maintenance action event and replacement of state.
// These facts are only returned under a retained apply.lock and never satisfy
// a completion check. The general mutation gate and journal are untouched.
func LookupMaintenanceBatch(root, id string) (BatchJournal, error) {
	ordinary, first := LookupBatch(root, id)
	if first == nil || !operationID(id) {
		return ordinary, first
	}
	s, e := locate(root)
	if e != nil {
		return ordinary, first
	}
	var observed BatchJournal
	e = s.locked(func(held bool) error {
		if !held {
			return first
		}
		j, err := s.interruptedMaintenanceSnapshot(id)
		if err != nil {
			return err
		}
		// Validate the original on-disk checkpoint against exactly its event
		// prefix, then bind the trailing event independently.
		raw := j.raw["events.jsonl"]
		if len(raw) == 0 || raw[len(raw)-1] != '\n' {
			return first
		}
		n := bytes.LastIndexByte(raw[:len(raw)-1], '\n') + 1
		if n <= 0 {
			return first
		}
		j.raw["events.jsonl"] = raw[:n]
		if err = j.parse(); err != nil || j.state == nil || j.plan["writer"] != "client-artifact-maintenance" ||
			j.plan["mutation_family"] != "cleanup_client_artifacts" || j.plan["schema_version"] != "larj.child-operation-plan.v1" {
			return first
		}
		v, err := decode(raw[n : len(raw)-1])
		tail := obj(v)
		action := "cleanup_client_artifacts:" + id
		if err != nil || len(tail) != 7 || tail["action_id"] != action || tail["operation_id"] != id ||
			tail["plan_sha256"] != j.plan["plan_sha256"] || !numberEq(tail["sequence"], len(j.events)+1) {
			return first
		}
		if _, err = time.Parse(time.RFC3339Nano, text(tail["recorded_at"])); err != nil {
			return first
		}
		state, last := j.state, j.events[len(j.events)-1]
		stage := text(tail["event"])
		switch stage {
		case "mutation_started":
			if tail["modified"] != false || state["modified"] != false || state["mutation_started"] != false ||
				state["phase"] != "preflight" || state["current_action_state"] != "not_started" || !has(text(last["event"]), "plan_accepted", "preflight_retried") {
				return first
			}
		case "mutation_observed":
			if tail["modified"] != true || state["modified"] != false || state["mutation_started"] != true ||
				state["current_action_state"] != "mutation_started" || last["event"] != "mutation_started" ||
				last["action_id"] != action || last["modified"] != false {
				return first
			}
		case "verified":
			if tail["modified"] != true || state["modified"] != true || state["mutation_started"] != true ||
				state["current_action_state"] != "mutation_observed" || last["event"] != "mutation_observed" ||
				last["action_id"] != action || last["modified"] != true {
				return first
			}
		default:
			return first
		}
		state["phase"], state["goal_status"], state["goal_satisfied"] = "recovery_required", "unknown", false
		state["current_action_state"], state["mutation_started"], state["modified"] = stage, true, tail["modified"]
		j.events = append(j.events, tail)
		if err = s.checkBinding(); err != nil {
			return err
		}
		observed = j.public()
		return nil
	})
	if e != nil {
		return ordinary, first
	}
	return observed, nil
}

// A replacement interrupted after creating its temporary file may leave one
// .ratel-transaction-<nonce>. Its bytes are never used as authority.
func (s store) interruptedMaintenanceSnapshot(id string) (*journal, error) {
	fail := errors.New("maintenance interrupted checkpoint could not be bound")
	j := &journal{id: id, root: s.root, dir: filepath.Join(s.operations, id), raw: map[string][]byte{}, locked: true}
	if e := dirPath(j.dir); e != nil {
		return nil, e
	}
	entries, e := os.ReadDir(j.dir)
	if e != nil || len(entries) < 4 || len(entries) > 5 {
		return nil, fail
	}
	orphans := 0
	for _, entry := range entries {
		name := entry.Name()
		if has(name, "plan.json", "state.json", "events.jsonl", "apply.lock") {
			b, e := readFile(filepath.Join(j.dir, name))
			if e != nil {
				return nil, e
			}
			j.raw[name] = b
			continue
		}
		digits, ok := strings.CutPrefix(name, ".ratel-transaction-")
		_, err := hex.DecodeString(digits)
		st, errStat := entry.Info()
		if !ok || len(digits) != 32 || err != nil || errStat != nil || !st.Mode().IsRegular() || reparse(st) || orphans != 0 {
			return nil, fail
		}
		orphans++
	}
	if len(j.raw) != 4 {
		return nil, fail
	}
	return j, nil
}
