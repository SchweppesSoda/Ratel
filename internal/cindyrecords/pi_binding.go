package cindyrecords

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/records"
)

func piNamespace(o options, ns []namespace) (namespace, error) {
	if len(ns) != 1 || len(o["engine"]) != 1 || len(o["cindy_root"]) != 1 || len(o["cindy_db"]) != 1 || len(o["cindy_codex_home"]) != 0 {
		return namespace{}, bad("cindy_pi_single_profile_required")
	}
	n := ns[0]
	agent := filepath.Join(n.root, "pi-agent-home")
	n.home = filepath.Join(agent, "sessions")
	return checkedCindyStore(o, n)
}

func piCatalogRows(n namespace) (map[string]doc, error) {
	rows, err := records.CindyPiHandles(n.root)
	if err != nil {
		return nil, err
	}
	byPath := map[string]doc{}
	for _, row := range rows {
		byPath[str(row["path"])] = row
	}
	return byPath, nil
}

// Translate an exact header ID to its reference path. A deleted frontend
// row with no pointer and an orphan file remain independent selections.
func piSelectors(refs []binding, ids []string, rows map[string]doc) ([]string, []string, error) {
	mapped := map[string]bool{}
	for _, b := range refs {
		if b.host == "local" {
			mapped[str(b.handle)] = true
		}
	}
	var paths, selectors []string
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			return nil, nil, bad("blank Pi selector")
		}
		path := ""
		for p, row := range rows {
			if strings.HasPrefix(str(row["record_id"]), id) {
				if path != "" {
					return nil, nil, bad("ambiguous Pi header selector")
				}
				path = p
			}
		}
		if path == "" {
			selectors = append(selectors, id)
			continue
		}
		for _, b := range refs {
			if strings.HasPrefix(b.id, id) {
				return nil, nil, bad("ambiguous Pi and Cindy selector")
			}
		}
		if mapped[path] {
			selectors = append(selectors, path)
		} else if !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	if len(ids) == 0 {
		for path := range rows {
			if !mapped[path] {
				paths = append(paths, path)
			}
		}
	}
	slices.Sort(paths)
	return selectors, paths, nil
}
