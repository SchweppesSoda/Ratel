package legacy

import "errors"

// WithApprovedReceipt checks the same plan and receipt seen by the caller
// under the original physical gate. A different valid receipt for the same
// plan cannot certify the observations used by this verification.
func WithApprovedReceipt(root, id, planHash string, first map[string]any, verify func() error) error {
	if verify == nil || first["plan_sha256"] != planHash || validateReceipt(first, id) != nil {
		return errors.New("invalid receipt verification binding")
	}
	witness := text(first["receipt_sha256"])
	return WithObservedBatch(root, id, planHash, func(j BatchJournal) error {
		if j.Receipt["receipt_sha256"] != witness {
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
	if !j.BoundTo(hash) {
		return false, false
	}
	return j.MutationFacts()
}
