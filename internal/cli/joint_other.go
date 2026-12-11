//go:build !windows

package cli

func jointOperation([]string, Options) (any, int, bool) { return nil, 0, false }
