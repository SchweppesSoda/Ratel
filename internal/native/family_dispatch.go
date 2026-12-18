package native

import "errors"

// Each extra request is an edge-free Guardian leaf. Only the leaf, its title
// lines and the parent's derived child list may change before the next RPC.
func (z writeProof) deleteFamily(original *catalog, o options, requests []string, srv *server, check func(*server) error, observed func() error) error {
	removed := map[string]bool{}
	index := str(z.titleIndex["before"])
	previous := original
	for i, id := range requests {
		// Each successful native request can replace the title file. Bind
		// the next step to the verified survivors, including the final root.
		step, err := freezeTitleIndex(previous, []string{id})
		if err != nil {
			return err
		}
		if step != nil {
			if step["before"] != index {
				return changed
			}
			index = str(step["after"])
		} else if index != "" {
			// An untitled member still depends on the survivors of prior steps.
			raw, _, e := previous.observedTitleIndex()
			if e != nil || sha(raw) != index {
				return changed
			}
		}
		if i == len(requests)-1 {
			if index != str(z.titleIndex["after"]) {
				return changed
			}
			return srv.request(i+2, "thread/delete", doc{"threadId": id})
		}
		if err = srv.request(i+2, "thread/delete", doc{"threadId": id}); err != nil {
			return err
		}
		// The timeout is per request. Give the next inspection and request
		// their own budget only after a confirmed reply, never after expiry.
		if !srv.timer.Stop() {
			return errors.New("native family request deadline expired")
		}
		srv.timer.Reset(srv.timeout)
		removed[id] = true
		if err = z.validateSource(o); err != nil {
			return err
		}
		current := preparedSnapshot(z.root)
		if err = z.checkReviewChange(original, current, removed); err != nil {
			return err
		}
		if index != "" {
			raw, _, err := current.observedTitleIndex()
			if err != nil {
				return err
			}
			if sha(raw) != index {
				return changed
			}
		}
		if err = observed(); err != nil {
			return err
		}
		if err = check(srv); err != nil {
			return err
		}
		previous = current
	}
	return unproven
}

func (z writeProof) checkReviewChange(original, current *catalog, removed map[string]bool) error {
	if current.writeSchemaIssue != "" {
		return errors.New(current.writeSchemaIssue)
	}
	// Restore only the derived child names in this disposable observation.
	// An actual remaining edge, row, index entry or rollout still has a leaf
	// digest of its own and fails the exact survivor comparison.
	for id := range removed {
		for parent := range original.parents[id] {
			if current.children[parent] == nil {
				current.children[parent] = map[string]bool{}
			}
			current.children[parent][id] = true
		}
	}
	values, err := digestLeaves(current, true)
	if err != nil {
		return err
	}
	if !survivorsEqual(z.leaves, values, removed) {
		return changed
	}
	return nil
}
