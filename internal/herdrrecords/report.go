package herdrrecords

import (
	"github.com/SchweppesSoda/Ratel/internal/refreport"
	"slices"
	"strings"
)

const capabilityReason = "Herdr observations are inventory-only; native roots and complete writer ownership remain unproven"

func last(o map[string][]string, k string) string {
	a := o[k]
	if len(a) == 0 {
		return ""
	}
	return a[len(a)-1]
}

func (s sourceRef) target() (refreport.Row, error) {
	a := s.item
	e := a.agent
	if !supportedEngine(a.source, a.agent) {
		e = "unsupported:" + a.agent
	}
	e = refreport.EngineName(e)
	frontend := s.session + "/" + strings.TrimSuffix(a.locator, "/agent_session")
	parts := []string{"herdr", s.canonical, s.session, a.locator, s.role, a.source, a.agent, a.kind, a.value}
	if s.liveNamespace != "" {
		parts = append(parts, s.liveNamespace)
	}
	key, err := refreport.PythonJSON(parts, true)
	if err != nil {
		return refreport.Row{}, err
	}
	life := "unknown"
	if s.liveNamespace != "" {
		life = "live"
	} else if s.role == "restore" {
		life = "restorable"
	}
	ns := "local"
	if a.kind == "path" && !localLocator(a.value) {
		ns = "opaque"
	}
	ref := doc{"client": "herdr", "source": s.source, "frontend_id": frontend, "raw_backend": a.agent, "engine": e, "binding_key": key, "kind": s.role, "lifecycle": life, "source_locator": a.locator, "evidence_complete": s.complete, "host": "local", "path_namespace": ns, "opaque_native_locator": a.value}
	id := ""
	if a.kind == "id" {
		id = a.value
	}
	return refreport.Unverified("herdr", capabilityReason, e, s.root, id, frontend, key, ref, s.complete), nil
}

// Run inventories published v3 metadata and the explicitly requested protocol 22 view. No native record or
// writer can be inferred from a pane ID, cwd, or persisted launch arguments.
func Run(o map[string][]string) (any, int) {
	if len(o["herdr_bindings"]) > 0 {
		return refreport.Rejected("herdr", "explicit Herdr native ownership requires its qualified binding adapter")
	}
	if last(o, "include_titles") == "true" {
		return refreport.Invalid("ValueError", "--include-titles requires --client t3code")
	}
	if v := o["platform"]; len(v) > 0 && !slices.Contains(v, "all") && !slices.Contains(v, "herdr") {
		return refreport.Invalid("ValueError", "--client herdr and --platform "+strings.Join(v, ",")+" conflict")
	}
	if len(o["record_id"]) > 0 && len(o["thread_id"]) > 0 && !slices.Equal(o["record_id"], o["thread_id"]) {
		return refreport.Invalid("ValueError", "--record-id and --thread-id must agree when used together")
	}
	roots, code := rootsFor(o)
	inspect := last(o, "inspect_clients") == "true"
	i := inventory{errors: []doc{}, owners: map[string]doc{}}
	if code == "herdr_local_path_unproven" {
		return refreport.Invalid("HerdrDiscoveryError", code)
	}
	if code != "" {
		i.issue("", "", code, true)
		if inspect {
			i.inspect("", nil, 0, "")
		}
	}
	owners := i.collectProfiles(roots, o, inspect)
	seenBindings := map[string]bool{}
	rows := []refreport.Row{}
	for _, r := range i.refs {
		row, e := r.target()
		if e != nil {
			return refreport.Rejected("herdr", "herdr_reference_encoding_unavailable")
		}
		if !seenBindings[row.Binding] {
			rows = append(rows, row)
			seenBindings[row.Binding] = true
		}
	}
	report := refreport.Input{Client: "herdr", Reason: capabilityReason, Scope: "persisted_metadata", InspectedScope: "persisted_and_live_metadata", Declared: []string{"codex", "claude", "pi"}, Rows: rows, Errors: i.errors, Owners: i.owners}
	v, rc := report.Render(o)
	expandRuntimeOwners(v, owners)
	return v, rc
}
