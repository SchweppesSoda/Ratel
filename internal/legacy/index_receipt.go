package legacy

import "errors"

// WithIndexReceipt compares the exact receipt observed by the caller while
// the existing physical mutation gate remains held through fresh verification.
func WithIndexReceipt(root, id string, first map[string]any, verify func() error) error {
	witness := text(first["receipt_sha256"])
	if !validSHA(witness) {
		return errors.New("missing original legacy-index receipt")
	}
	return withReceipt(root, id, text(first["plan_sha256"]), witness, verify)
}

// Keep the approved end-state hash and a digest of the observed native proof.
// This allows ID-only verification without retaining native metadata or bytes.
// A historical result without the modern observations keeps its original shape.
func (j *journal) compactIndexProof(out doc) error {
	auth := obj(j.plan["authorization"])
	if auth["mutation_kind"] != "repair_legacy_index" || j.result["goal_status"] != "complete" || j.result["legacy_repair_proof"] == nil {
		return nil
	}
	actions := list(auth["root_actions"])
	if len(actions) != 1 {
		return errors.New("cannot compact an ambiguous legacy-index approval")
	}
	aid := obj(actions[0])
	goal := obj(aid["impact"])["legacy_expected_sha256"]
	if aid["kind"] != "repair_legacy_index" || !validSHA(goal) {
		return errors.New("cannot compact a legacy-index approval without the original end-state hash")
	}
	p := obj(j.result["legacy_repair_proof"])
	if len(p) != 5 || !validSHA(p["database_sha256"]) || !validSHA(p["live_evidence_sha256"]) || !validSHA(p["frontend_roots_sha256"]) {
		return errors.New("cannot compact incomplete legacy-index physical evidence")
	}
	for _, name := range []string{"directory", "index_file"} {
		id := obj(p[name])
		if len(id) != 2 || id["device"] == nil || id["inode"] == nil {
			return errors.New("cannot compact legacy-index evidence without original file identities")
		}
	}
	b, e := canonical(p)
	if e != nil {
		return e
	}
	out["legacy_index_evidence_sha256"] = hashBytes(b)
	out["legacy_index_expected_sha256"] = goal
	return nil
}
