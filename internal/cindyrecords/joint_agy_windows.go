package cindyrecords

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

// Only the local desktop agy-acp plugin has a qualified CLI store. Neither
// the active subscription nor a matching title identifies a historical row.
func agyNamespace(o options, ns []namespace) (namespace, error) {
	if len(ns) != 1 || len(o["antigravity_root"]) != 1 || len(o["antigravity_bin"]) != 1 || len(o["cindy_root"]) != 1 || len(o["cindy_db"]) != 1 {
		return namespace{}, bad("cindy_joint_explicit_agy_binding_required")
	}
	user, err := os.UserHomeDir()
	root := last(o, "antigravity_root")
	if err != nil || legacy.PathSpelling(root) != legacy.PathSpelling(filepath.Join(user, ".gemini", "antigravity-cli")) || !strings.EqualFold(filepath.Base(last(o, "antigravity_bin")), "agy.exe") {
		return namespace{}, bad("cindy_joint_agy_cli_home_unqualified")
	}
	n := ns[0]
	n.home = root
	if embeddedCindyHome(n) {
		return namespace{}, bad("cindy_joint_embedded_native_writer_conflicts_with_profile_lease")
	}
	return checkedCindyStore(o, n)
}

func agySelection(items []binding, ids []string) (binding, []string, error) {
	var selected binding
	for _, b := range items {
		if b.boundary != nil || !slices.Contains(ids, b.id) && !slices.Contains(ids, "cindy:"+b.id) {
			continue
		}
		if selected.id != "" || b.engine != "antigravity" || b.source != "desktop" || b.host != "local" || !cindyThreadID.MatchString(str(b.handle)) {
			return binding{}, nil, bad("cindy_joint_local_agy_required")
		}
		selected = b
	}
	id := str(selected.handle)
	if selected.id == "" || len(ids) != 1 && (len(ids) != 2 || !slices.Contains(ids, id) || selected.id == id) {
		return binding{}, nil, bad("cindy_joint_exact_agy_selection_required")
	}
	for _, b := range items {
		if b.id == selected.id && b.boundary == nil {
			continue
		}
		if b.id == selected.id || str(b.handle) == id || str(b.foreign) == id {
			return binding{}, nil, bad("cindy_joint_protective_reference")
		}
	}
	return selected, []string{id}, nil
}
