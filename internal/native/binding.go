package native

import "errors"

// NativeCatalogRows projects one explicit owner for a frontend reference
// reconciliation. No runtime or desktop-side binding is inferred or opened.
func NativeCatalogRows(root string) ([]map[string]any, error) {
	c := snapshot(root)
	if len(c.failures) != 0 {
		return nil, errors.New("native_inventory_incomplete")
	}
	c.lineage()
	return selectedRows(c, options{})
}

// BindingIDs returns independently observed native artifacts for an explicit
// owner. An incomplete scan cannot support a frontend ownership assertion.
func BindingIDs(root string) (map[string]bool, error) {
	c := snapshot(root)
	if len(c.failures) > 0 {
		return nil, errors.New("native_inventory_incomplete")
	}
	ids := map[string]bool{}
	for _, id := range c.ids() {
		if c.rows[id] != nil || len(c.rollouts[id]) > 0 {
			ids[id] = true
		}
	}
	return ids, nil
}
