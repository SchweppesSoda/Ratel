package cindyrecords

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/agy"
)

// PairedImage returns a private candidate image. The caller pins the original
// bytes and the profile membership through the independent executor check.
func PairedImage(root, database, task, alias, nativeID string) (map[string]any, []byte, error) {
	if root != filepath.Dir(database) || archived(filepath.Base(database)) || !strings.HasPrefix(filepath.Base(database), "cindy-") || filepath.Ext(database) != ".db" {
		return nil, nil, bad("cindy_ssh_account_unverified")
	}
	if e := cindyClosed(); e != nil {
		return nil, nil, e
	}
	s, e := readController(database, root, task, false)
	if e != nil {
		return nil, nil, e
	}
	if s.proof["execution_host"] != "ssh:"+alias || s.proof["engine"] != "codex" || s.proof["native_id"] != nativeID {
		return nil, nil, bad("cindy_ssh_locator_changed")
	}
	e = agy.ReadReplica(database, func(ctx context.Context, db *sql.DB) error {
		var matches int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sessions WHERE sdk_session_id=?", nativeID).Scan(&matches); err != nil || matches != 1 {
			return bad("cindy_ssh_shared_history")
		}
		return nil
	})
	if e != nil {
		return nil, nil, e
	}
	f := cindyFrozen{database: database, profile: root, id: task, proof: s.proof, evidence: s.evidence}
	img, e := transformController(f, s.witness)
	if e != nil {
		return nil, nil, e
	}
	return doc{"owner": s.proof, "witness": s.witness, "evidence": s.evidence}, img.new, nil
}

func PairedClosed() error { return cindyClosed() }
