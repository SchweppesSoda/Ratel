package herdrrecords

import (
	"bytes"
	"strconv"
	"strings"
)

// MarkerPID validates a persisted endpoint marker before an offline lease.
func MarkerPID(raw []byte) (uint32, bool) {
	if markerError(raw) != "" {
		return 0, false
	}
	left, _, _ := bytes.Cut(raw, []byte(":"))
	pid, _ := strconv.ParseUint(string(left), 10, 32)
	return uint32(pid), true
}

// Validate the bytes from the qualified marker handle.
func markerError(raw []byte) string {
	left, right, ok := bytes.Cut(raw, []byte(":"))
	if !ok || len(left) == 0 || len(right) == 0 {
		return "live_marker_invalid"
	}
	if bytes.IndexFunc(append(append([]byte{}, left...), right...), func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return "live_marker_invalid"
	}
	pid, e := strconv.ParseUint(string(left), 10, 32)
	if e != nil || pid == 0 {
		return "live_marker_invalid"
	}
	timePart := strings.TrimLeft(string(right), "0")
	if len(timePart) > len(maxEpoch) || len(timePart) == len(maxEpoch) && timePart > maxEpoch {
		return "live_marker_invalid"
	}
	return ""
}
