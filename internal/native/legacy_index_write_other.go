//go:build !windows

package native

import "errors"

func aggregateWritable(root string, trees map[string]doc) error {
	return errors.New("an atomic inode- and membership-bound legacy-index writer is unavailable on this substrate")
}
func executeAggregate(initial *aggregateSnapshot, p, a doc) (doc, error) {
	return nil, aggregateWritable(initial.root, initial.trees)
}
