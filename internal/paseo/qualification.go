package paseo

import "slices"

// Opaque, restoration-bearing containers need their own product schema before
// a discovery result can bind their native records. Normal listing permits them.
func bindingContainers(value Doc) bool {
	for field, allowed := range map[string][]string{
		"persistence": {"provider", "sessionId", "nativeHandle", "metadata"},
		"runtimeInfo": {"provider", "sessionId", "model", "thinkingOptionId", "modeId", "extra"},
		"owner":       {"kind", "daemonId", "executionId"},
	} {
		if value[field] == nil {
			continue
		}
		d, ok := value[field].(Doc)
		if !ok {
			return false
		}
		for k := range d {
			if !slices.Contains(allowed, k) {
				return false
			}
		}
		for _, k := range []string{"metadata", "extra"} {
			if x, exists := d[k]; exists {
				if _, ok := x.(Doc); !ok {
					return false
				}
			}
		}
	}
	for _, field := range []string{"features", "config"} {
		if x := value[field]; x != nil {
			d, ok := x.(Doc)
			if !ok || len(d) != 0 {
				return false
			}
		}
	}
	if labels, ok := value["labels"].(Doc); ok {
		for _, v := range labels {
			if _, ok := v.(string); !ok {
				return false
			}
		}
	}
	return true
}
