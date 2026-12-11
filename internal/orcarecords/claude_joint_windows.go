package orcarecords

import (
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// The first Claude handle is minted from the Orca session ID. A resumed
// handle may advance the cursor but cannot change the owned transcript.
func (s *jointSnapshot) claudeOwner(r record) error {
	sum := sha256.Sum256([]byte("orca-claude:" + r.id))
	sum[6] = sum[6]&15 | 64
	sum[8] = sum[8]&63 | 128
	id := fmt.Sprintf("%x-%x-%x-%x-%x", sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
	if r.claudeLaunch == "" || r.claudeLaunch != r.home || hostfs.Local(s.bin) == "" ||
		inDir(physical(s.home), physical(s.root)) || inDir(physical(s.root), physical(s.home)) ||
		len(s.ids) != 1 || s.ids[0] != id || len(s.handles) != 1 || s.handles[0] != id ||
		r.handles[0].origin != "created" || r.handles[len(r.handles)-1].cursor == "" {
		return errors.New("orca_claude_launch_or_handle_unproven")
	}
	for _, h := range r.handles {
		if h.cursor != "" {
			s.cursors = append(s.cursors, h.cursor)
		}
	}
	return nil
}
