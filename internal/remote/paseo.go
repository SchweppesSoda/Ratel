package remote

import (
	"encoding/json"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/paseo"
)

func paseoRecords(root string) ([]object, error) {
	registry, e := paseo.List(root)
	if e != nil {
		return nil, e
	}
	settings := object{}
	if raw, e := safeFileData(filepath.Join(root, "config.json"), 1<<20); e == nil {
		conf, err := decode(raw)
		if err != nil || conf["version"] != json.Number("1") {
			settings = nil
		} else {
			agents, _ := conf["agents"].(object)
			settings, _ = agents["providers"].(object)
		}
	}
	rows := make([]object, 0, len(registry))
	for _, r := range registry {
		entry := object{"record_id": r.ID, "provider": r.Provider, "status": r.Status, "references": r.References, "opaque_session_handle_present": r.OpaqueSession, "opaque_native_handle_present": r.OpaqueNative, "native_handle_projected": r.Projected}
		if r.Owner != nil {
			entry["hub_execution"] = r.Owner
		}
		if r.Parent != "" {
			var server any
			if r.Server != "" {
				server = r.Server
			}
			entry["parent_agent"] = object{"agent_id": r.Parent, "server_id": server}
		}
		provider, _ := settings[r.Provider].(object)
		if r.Provider == "opencode" || !oneOf(r.Provider, "codex", "claude", "pi", "omp", "copilot") && provider["extends"] == "opencode" {
			route := "unverified"
			if settings != nil {
				base, _ := settings["opencode"].(object)
				var address any = ""
				valid := true
				for _, layer := range []object{base, provider} {
					if v, ok := layer["env"]; ok {
						env, ok := v.(object)
						if !ok {
							valid = false
							break
						}
						if s, ok := env["PASEO_OPENCODE_SERVER_URL"]; ok {
							address = s
						}
					}
				}
				if s, ok := address.(string); valid && ok {
					if strings.TrimSpace(s) == "" {
						route = "daemon_runtime_selection"
					} else if u, e := url.Parse(strings.TrimSpace(s)); e == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil {
						route = "configured_server"
					}
				}
			}
			entry["opencode_configured_route"] = route
		}
		// Convert the typed local projection before using the wire encoder.
		refs := make([]object, 0, len(r.References))
		for _, h := range r.References {
			refs = append(refs, object{"provider": h.Provider, "kind": h.Kind, "value": h.Value, "locator": h.Locator})
		}
		entry["references"] = refs
		rows = append(rows, entry)
	}
	return rows, nil
}
