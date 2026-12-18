package native

import "errors"

// RemoteRecords returns the default Python worker's metadata-only native wire
// shape. A remote call never emits a title, local cwd, or opaque rollout body.
func RemoteRecords(root string) ([]map[string]any, error) {
	if _, e := localDir(root); e != nil {
		return nil, e
	}
	c := snapshot(root)
	if len(c.failures) > 0 {
		return nil, errors.New("remote_native_inventory_incomplete")
	}
	rows := []doc{}
	for _, id := range c.ids() {
		if c.rows[id] != nil || len(c.rollouts[id]) > 0 {
			rows = append(rows, doc{"record_id": id})
		}
	}
	return rows, nil
}
