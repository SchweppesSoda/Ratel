package remote

import (
	"errors"
	"golang.org/x/sys/windows/registry"
)

func t3PolicyAllows() bool {
	if !jsonPolicyAllows(`C:\Program Files\T3Code\policy.json`) {
		return false
	}
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Policies\T3Tools\T3Code`, registry.READ|registry.WOW64_64KEY)
	if errors.Is(err, registry.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	defer k.Close()
	for _, key := range []string{"Policy", "Settings", "ProviderInstances", "MaxRuntimeMode"} {
		val, kind, e := k.GetStringValue(key)
		if errors.Is(e, registry.ErrNotExist) {
			continue
		}
		if e != nil || kind != registry.SZ {
			return false
		}
		if key == "Policy" {
			d, e := decode([]byte(val))
			return e == nil && t3DocumentAllows(d)
		}
		if val == "" {
			continue
		}
		switch key {
		case "Settings":
			d, e := decode([]byte(val))
			if e != nil || !t3DocumentAllows(object{"settings": d}) {
				return false
			}
		case "ProviderInstances":
			d, e := decode([]byte(val))
			if e != nil || len(d) != 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}
