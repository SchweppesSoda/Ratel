package legacy

import "errors"

// WithApprovedReceipt keeps the original mutation gate held while a verifier
// checks an exported plan against the physical native store. It cannot recreate
// a journal, remove an apply marker, replay an action or replace a receipt.
func WithApprovedReceipt(root, id, hash string, verify func() error) error {
	return withReceipt(root, id, hash, "", verify)
}

func withReceipt(root, id, hash, exactReceipt string, verify func() error) error {
	if !operationID(id) || !validSHA(hash) || verify == nil {
		return errors.New("invalid receipt verification binding")
	}
	s, err := locate(root)
	if err != nil {
		return err
	}
	return s.locked(func(held bool) error {
		if !held {
			return errors.New("receipt root unavailable")
		}
		j, e := s.loadBatch(id)
		if e != nil {
			return e
		}
		if j.locked || j.receipt == nil || text(j.receipt["plan_sha256"]) != hash {
			return errors.New("receipt does not attest to this plan")
		}
		if exactReceipt != "" && text(j.receipt["receipt_sha256"]) != exactReceipt {
			return errors.New("the receipt changed before physical verification")
		}
		return verify()
	})
}

// ContendedBatchFacts observes only positive, historical facts from matching
// read-only snapshots. It neither admits a writer nor certifies completion.
func ContendedBatchFacts(root, id, hash string) (bool, bool) {
	if !operationID(id) || !validSHA(hash) {
		return false, false
	}
	j, e := contendedJournal(root, id)
	if e != nil {
		return false, false
	}
	owner := j.Plan
	if owner == nil {
		owner = j.Receipt
	}
	if text(owner["plan_sha256"]) != hash {
		return false, false
	}
	changed, started := false, false
	for _, m := range []doc{j.State, j.Result, j.Receipt} {
		changed = changed || m["modified"] == true
		started = started || m["mutation_started"] == true
	}
	for _, ev := range j.Events {
		started = started || ev["event"] == "mutation_started"
		if ev["event"] == "mutation_observed" && ev["modified"] == true {
			started, changed = true, true
		}
	}
	return changed, started
}
