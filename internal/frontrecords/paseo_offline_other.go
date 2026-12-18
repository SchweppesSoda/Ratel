//go:build !windows

package frontrecords

func boundOfflineWrite(words []string, opts options) (any, int, bool) { return nil, 0, false }
