package t3binding

import (
	"context"
	"database/sql"
	"slices"
)

// InventoryVersion identifies the DDL used for the projected record list.
// A database-only plan checks workflow and settle state separately. Inventory
// alone never qualifies the historical handles for a joint native operation.
func InventoryVersion(ctx context.Context, tx *sql.Tx) (string, error) {
	digest, err := (reader{ctx: ctx, tx: tx}).schemaDigest()
	if err != nil {
		return "", err
	}
	if digest == "519f5f3571ee77bdca789cfb9e5d8307aa82829630905a5ccc6d1949a0ef2f32" {
		return "0.1.16-nightly.20261209.5967", nil
	}
	if v := schemaVersions[digest]; v != "" {
		return v, nil
	}
	return "", unverified
}

// QualifyInventory qualifies a read-only observation of the original database.
func QualifyInventory(ctx context.Context, tx *sql.Tx) error {
	_, err := InventoryVersion(ctx, tx)
	return err
}

// ThreadTables returns the audited per-thread projections and event stores.
// The aggregate event store uses stream_id instead of thread_id.
func ThreadTables() []string { return slices.Clone(threadTables) }
