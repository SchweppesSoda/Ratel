package paseo

import (
	"crypto/sha256"
	"fmt"
)

func publicSnapshot(raw Doc, r Row, path string, data []byte) Doc {
	d := Doc{"id": r.ID, "provider": r.Provider, "cwd": r.Cwd, "lastStatus": r.Status, "unrecognized_fields_present": r.Unknown, "internal": false, "resume_on_startup": false, "launch_environment_present": false, "opaque_session_handle_present": r.OpaqueSession, "opaque_native_handle_present": r.OpaqueNative, "native_handle_projected": r.Projected, "provider_metadata_present": false, "source": path, "fingerprint": fmt.Sprintf("%x", sha256.Sum256(data))}
	for _, k := range []string{"createdAt", "updatedAt", "workspaceId", "lastActivityAt", "lastUserMessageAt", "archivedAt", "internal"} {
		if v := raw[k]; v != nil {
			d[k] = v
		}
	}
	if v, ok := raw["resumeOnStartup"].(bool); ok {
		d["resume_on_startup"] = v
	}
	if v, ok := raw["launchEnv"].(Doc); ok {
		d["launch_environment_present"] = len(v) > 0
	}
	if r.Parent != "" {
		d["parent_agent_id"] = r.Parent
	}
	if r.Server != "" {
		d["parent_server_id"] = r.Server
	}
	if r.Owner != nil {
		d["owner"] = r.Owner
	}
	if v, ok := raw["persistence"].(Doc); ok {
		d["provider_metadata_present"] = v["metadata"] != nil
	}
	if r.Provider == "antigravity" {
		d["antigravity_handle_qualified"] = !r.OpaqueSession && len(r.References) != 0
	}
	refs := []Doc{}
	for _, h := range r.References {
		refs = append(refs, Doc{"provider": h.Provider, "kind": h.Kind, "value": h.Value, "locator": h.Locator})
	}
	d["references"] = refs
	return d
}
