package hostfs

import (
	"errors"
	"testing"

	"golang.org/x/sys/windows"
)

func TestProcessImageWalk(t *testing.T) {
	unavailable, busy := errors.New("unavailable"), errors.New("busy")
	for _, tc := range []struct {
		name      string
		rows      []string
		end, want error
	}{
		{"finished", []string{"helper.EXE"}, windows.ERROR_NO_MORE_FILES, nil},
		{"matched", []string{"helper.EXE", "Busy.exe"}, windows.ERROR_NO_MORE_FILES, busy},
		{"partial", []string{"helper.exe"}, windows.ERROR_ACCESS_DENIED, unavailable},
		{"empty", nil, windows.ERROR_NO_MORE_FILES, unavailable},
		{"anonymous", []string{""}, windows.ERROR_NO_MORE_FILES, unavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := 0
			next := func(row *windows.ProcessEntry32) error {
				if i == len(tc.rows) {
					return tc.end
				}
				row.ProcessID = uint32(i + 1)
				copy(row.ExeFile[:], windows.StringToUTF16(tc.rows[i]))
				i++
				return nil
			}
			got := walkImages(unavailable, next, func(pid uint32, name string) error {
				if pid == 2 && name == "busy.exe" {
					return busy
				}
				if name != "helper.exe" || pid != 1 {
					t.Fatal("unexpected image", pid, name)
				}
				return nil
			})
			if got != tc.want {
				t.Fatal(got)
			}
		})
	}
}
