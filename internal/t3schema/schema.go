// Package t3schema shares T3's observed storage layout without importing
// any native discovery, binding decisions or writers.
package t3schema

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

var unverified = errors.New("unverified local evidence")

// InertOwnerJournal accepts one invalidated SQLite header sector with no
// magic, pages or records. Only the nonce and an unset or valid page size
// may vary. The caller separately proves an empty owner and file membership.
func InertOwnerJournal(raw []byte) bool {
	if len(raw) != 512 {
		return false
	}
	size := binary.BigEndian.Uint32(raw[24:28])
	if size != 0 && (size < 512 || size > 65536 || size&(size-1) != 0) {
		return false
	}
	var sector [512]byte
	copy(sector[12:16], raw[12:16])
	binary.BigEndian.PutUint32(sector[20:24], 512)
	binary.BigEndian.PutUint32(sector[24:28], size)
	return sector == [512]byte(raw)
}

const projectDDL5258 = "b9d6d601e7117f3275e38c3986a11935da5659147fba1f3651debe822076ede4"

var schemaVersions = map[string]string{
	"466816bf98a250aab6e9863cd452fc54fc8a243eb4044a7660494c1efeba6c77": "0.1.8-nightly.20261107.4301",
	"b956680f38c8fc790b2275317232255dd761234b46b24855564de3b9d047bd60": "0.1.10-nightly.20261112.4580",
	"e93d13addb49ee283644be34090841b7d355595762e2c68abb56895e9daf5a18": "0.1.10-nightly.20261113.4616",
	"0dfe57d1ba35dcf89633bd05248f3d6db0ff2d83a3bd04bad588f7e01ba9b38c": "0.1.11-nightly.20261119.4928",
	"71ac5099ec0b99249e287bf854c9c3c116708912ba819c0199ebf8efd9140c00": "0.1.13-nightly.20261125.5245",
	projectDDL5258: "0.1.13-nightly.20261125.5258",
}

var threadTables = []string{
	"mcp_app_model_context",
	"projection_thread_messages",
	"projection_thread_pull_requests",
	"projection_thread_sessions",
	"provider_session_runtime",
	"projection_threads",
	"orchestration_v2_command_receipts",
	"orchestration_v2_effect_outbox",
	"orchestration_v2_events",
	"orchestration_v2_legacy_imports",
	"orchestration_v2_thread_launch_workflows",
	"orchestration_v2_turn_item_positions",
	"orchestration_v2_projection_checkpoint_scopes",
	"orchestration_v2_projection_checkpoints",
	"orchestration_v2_projection_context_handoffs",
	"orchestration_v2_projection_messages",
	"orchestration_v2_projection_nodes",
	"orchestration_v2_projection_plans",
	"orchestration_v2_projection_provider_session_bindings",
	"orchestration_v2_projection_provider_sessions",
	"orchestration_v2_projection_provider_threads",
	"orchestration_v2_projection_provider_turns",
	"orchestration_v2_projection_run_attempts",
	"orchestration_v2_projection_runs",
	"orchestration_v2_projection_runtime_requests",
	"orchestration_v2_projection_subagents",
	"orchestration_v2_projection_threads",
	"orchestration_v2_projection_turn_items",
	"orchestration_events",
}

func digestDDL(ctx context.Context, tx *sql.Tx) (string, error) {
	rows, err := tx.QueryContext(ctx, hostfs.SQLiteApplicationSchema)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	h := sha256.New()
	for n := 0; rows.Next(); n++ {
		var fields [4]any
		if n >= 20000 {
			return "", unverified
		}
		if err = rows.Scan(&fields[0], &fields[1], &fields[2], &fields[3]); err != nil {
			return "", err
		}
		for _, raw := range fields {
			if raw == nil {
				io.WriteString(h, "-1:")
				continue
			}
			value, ok := raw.(string)
			if !ok || len(value) > 1<<20 {
				return "", unverified
			}
			fmt.Fprintf(h, "%d:%s", len(value), value)
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), rows.Err()
}

// BindingSupported deliberately excludes inventory-only DDL.
func BindingSupported(ctx context.Context, tx *sql.Tx) bool {
	digest, err := digestDDL(ctx, tx)
	return err == nil && schemaVersions[digest] != ""
}

// InventoryVersion identifies the DDL used for the projected record list.
// A database-only plan checks workflow and settle state separately. Inventory
// alone never qualifies the historical handles for a joint native operation.
func InventoryVersion(ctx context.Context, tx *sql.Tx) (string, error) {
	digest, err := digestDDL(ctx, tx)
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
