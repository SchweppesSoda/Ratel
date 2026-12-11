package native

import (
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/records"
)

func hbPiHandles(f doc, stores map[[2]string]hbStore, target string) error {
	rows, e := records.BindingHandles("pi", str(f["native_root"]), str(f["pi_agent_dir"]))
	if e != nil {
		return e
	}
	ids, paths := map[string]bool{}, map[string]string{}
	for _, row := range rows {
		path, id := str(row["path"]), str(row["record_id"])
		name := legacy.PathSpelling(path)
		if id == "" || path == "" || ids[id] || paths[name] != "" {
			return hbErr("pi_header_ambiguous")
		}
		ids[id], paths[name] = true, id
		if id == target {
			f["session_path"] = path
		}
	}
	if !ids[target] {
		return hbErr("pi_header_missing")
	}
	for key, store := range stores {
		store.ids, store.paths = ids, paths
		stores[key] = store
	}
	return nil
}
