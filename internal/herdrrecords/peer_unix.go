//go:build !windows

package herdrrecords

import (
	"errors"
	"net"
	"os"
	"syscall"
	"time"
)

func parentMode(info os.FileInfo) (uint64, uint32) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0
	}
	return uint64(st.Mode), 0
}
func localEndpointOwner(info os.FileInfo) bool {
	s, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(s.Uid) == os.Geteuid()
}
func openEndpoint(raw, _ string, deadline time.Time) (deadlineStream, error) {
	d := net.Dialer{Deadline: deadline}
	c, e := d.Dial("unix", raw)
	if e != nil {
		return nil, wireFailure(e)
	}
	if e = c.SetDeadline(deadline); e != nil {
		c.Close()
		return nil, errors.New("live_endpoint_unavailable")
	}
	return c, nil
}
