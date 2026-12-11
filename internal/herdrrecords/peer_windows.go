package herdrrecords

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

func parentMode(info os.FileInfo) (uint64, uint32) {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return 0, 0
	}
	mode := uint64(040777)
	if data.FileAttributes&syscall.FILE_ATTRIBUTE_READONLY != 0 {
		mode &^= 0222
	}
	return mode, data.FileAttributes
}
func localEndpointOwner(_ os.FileInfo) bool { return true }

func openEndpoint(raw, marker string, deadline time.Time) (deadlineStream, error) {
	left, _, ok := strings.Cut(marker, ":")
	pid, e := strconv.ParseUint(left, 10, 32)
	if !ok || e != nil || pid == 0 {
		return nil, errors.New("live_marker_invalid")
	}
	name, e := windows.UTF16PtrFromString(`\\.\pipe\` + raw)
	if e != nil {
		return nil, errors.New("live_endpoint_unavailable")
	}
	for time.Now().Before(deadline) {
		h, e := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
		if errors.Is(e, windows.ERROR_PIPE_BUSY) {
			time.Sleep(2 * time.Millisecond)
			continue
		}
		if e != nil {
			return nil, errors.New("live_endpoint_unavailable")
		}
		var actual uint32
		if windows.GetNamedPipeServerProcessId(h, &actual) != nil || actual != uint32(pid) {
			windows.CloseHandle(h)
			return nil, errors.New("live_pipe_peer_unproven")
		}
		f := os.NewFile(uintptr(h), nameForPipe)
		if f == nil {
			windows.CloseHandle(h)
			return nil, errors.New("live_pipe_io_failed")
		}
		if e = f.SetDeadline(deadline); e != nil {
			f.Close()
			return nil, errors.New("live_pipe_io_failed")
		}
		return f, nil
	}
	return nil, errors.New("live_timeout")
}

const nameForPipe = "Herdr local metadata pipe"
