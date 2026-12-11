package legacy

import "errors"

// WithObservedBatch holds the existing physical mutation gate while the
// caller checks the matching journal and freshly observes the native store.
func WithObservedBatch(root, id, planHash string, observe func(BatchJournal) error) error {
	if !operationID(id) || !validSHA(planHash) || observe == nil {
		return errors.New("invalid native journal observation")
	}
	s, e := locate(root)
	if e != nil {
		return e
	}
	return s.locked(func(held bool) error {
		if !held {
			return errors.New("native journal gate unavailable")
		}
		j, e := s.loadBatch(id)
		if e != nil {
			return e
		}
		anchor := j.plan
		if anchor == nil {
			anchor = j.receipt
		}
		if j.locked || anchor["plan_sha256"] != planHash {
			return errors.New("original native journal unavailable or contended")
		}
		return observe(j.public())
	})
}
