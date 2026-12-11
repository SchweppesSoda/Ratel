package maintenance

// FrozenFile returns the Python-compatible proof of an ordinary, single-link
// file plus up to keep bytes from the same verified open handle.
func FrozenFile(root, relative string, limit, keep int64) (map[string]any, []byte, error) {
	return fileProof(root, relative, limit, keep)
}

// FrozenTree qualifies every directory and file of the explicit subtree.
func FrozenTree(root, relative string) (map[string]any, error) { return freezeUnit(root, relative) }
