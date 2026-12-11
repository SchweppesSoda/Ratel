//go:build !windows

package connection

import "os"

func pinPaseoFile(path string) (*os.File, error) { return nil, code("paseo_windows_bundle_required") }
