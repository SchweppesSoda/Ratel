package remote

import (
	"bytes"
	"errors"
	"os"
)

// T3ProviderPolicyAllows reports whether persisted settings can identify the active providers.
func T3ProviderPolicyAllows() bool { return t3PolicyAllows() }

func t3DocumentAllows(d object) bool {
	settings := object{}
	limits := object{}
	if has(d, "settings") {
		var ok bool
		settings, ok = d["settings"].(map[string]any)
		if !ok {
			return false
		}
	}
	if has(d, "limits") {
		var ok bool
		limits, ok = d["limits"].(map[string]any)
		if !ok {
			return false
		}
	}
	for k := range settings {
		if k == "providerInstances" || len(k) > 18 && k[:18] == "providerInstances." {
			return false
		}
	}
	if has(limits, "maxRuntimeMode") {
		return false
	}
	if has(limits, "providers") {
		p, ok := limits["providers"].(map[string]any)
		if !ok {
			return false
		}
		if v := p["instances"]; v != nil {
			switch x := v.(type) {
			case map[string]any:
				return len(x) == 0
			case []any:
				return len(x) == 0
			default:
				return false
			}
		}
	}
	return true
}
func jsonPolicyAllows(path string) bool {
	raw, err := safeFileData(path, 1<<20)
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	d, err := decode(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}))
	return err == nil && t3DocumentAllows(d)
}
