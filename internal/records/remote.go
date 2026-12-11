package records

import (
	"errors"
	"os"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// Remote lists the metadata carried by the original remote records reply.
// The worker owns validating and rechecking the physical remote owner on
// both sides of this scan. A caller must pass the owner's resolved Pi agent
// directory even when it is unrelated to its session directory.
func Remote(engine, root, agent string) ([]map[string]any, error) {
	return nativeHandles(engine, root, agent, false)
}

// BindingHandles retains cwd for independently verifying a Pi path and ID.
func BindingHandles(engine, root, agent string) ([]map[string]any, error) {
	return nativeHandles(engine, root, agent, true)
}

func nativeHandles(engine, root, agent string, binding bool) ([]map[string]any, error) {
	if hostfs.Local(root) == "" || engine == "pi" && hostfs.Local(agent) == "" {
		return nil, errors.New("remote_native_inventory_incomplete")
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return nil, e
	}
	var rows, fail []doc
	switch engine {
	case "pi":
		rows, fail = piCatalog(options{"pi_agent_dir": {agent}, "pi_session_dir": {root}}, home)
	case "claude":
		rows, fail = claudeCatalog(options{"claude_config_dir": {root}}, home)
	default:
		return nil, errors.New("remote_backend_unavailable")
	}
	if len(fail) > 0 {
		return nil, errors.New("remote_native_inventory_incomplete")
	}
	result := []doc{}
	for _, r := range rows {
		if stringAt(r, "_root") != root {
			return nil, errors.New("remote_owner_changed")
		}
		item := doc{"record_id": r["session_id"]}
		if engine == "pi" {
			item["path"] = r["_file"]
			if binding {
				item["cwd"] = r["cwd"]
			}
		}
		result = append(result, item)
	}
	return result, nil
}
