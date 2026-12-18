package native

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/records"
)

// Desktop never dispatches to a browser replica. Execution is mediated by
// the server. Pin the profile identity, and inspect actual recovery inputs
// at the receiving service. No cache inventory forms part of this approval.
var browserDispatchNames = []string{"Service Worker", "outbox", "queue"}

func consumerProof(src records.FrontendSource, target string, ids []string, list directoryListing, layout profileLayout, entries []string) (doc, error) {
	root := src.Path
	var dirs []any
	add := func(path string) error {
		d, e := directoryEvidence(path)
		if e == nil {
			dirs = append(dirs, d)
		}
		return e
	}
	if add(root) != nil || add(filepath.Dir(root)) != nil {
		return nil, unproven
	}
	files := doc{}
	switch layout {
	case cindyLocal:
		// A location can direct index repair to another home independently
		// of the rollout. A selected SDK binding with no verified location
		// could fall back to the external catalog.
		if err := cindyRoutes(root, target, ids, entries, add, files); err != nil {
			return nil, err
		}
	case paseoReplica, t3Replica:
		for _, name := range browserDispatchNames {
			if slices.ContainsFunc(entries, func(path string) bool { return strings.EqualFold(filepath.Base(path), name) }) {
				return nil, profileRisk("browser_background_dispatch_unverified")
			}
		}
	case paseoService, t3Service:
		p := businessProfile{scoped: true, root: root, layout: layout, dirs: dirs, files: files, listing: map[string][]string{}, remaining: 256 << 20}
		if err := p.collect(list, root, entries); err != nil {
			return nil, err
		}
		if layout == t3Service {
			if err := p.database(filepath.Join(root, "userdata", "statev2.sqlite"), inactiveT3); err != nil {
				return nil, profileRisk("t3_provider_or_launch_queue_unverified")
			}
			if _, err := idleOwner(filepath.Join(root, "userdata")); err != nil {
				return nil, profileRisk("t3_server_ownership_unverified")
			}
		} else {
			if paths := p.listing[filepath.Join(root, "creations")]; len(paths) > 0 {
				probe := &referenceProbe{counts: map[string]int{}}
				if err := scanCreations(paths, probe, nil); err != nil || probe.counts["workspace_receipts"] != probe.counts["creations"] || probe.counts["workspace_agent_claims"] != 0 {
					return nil, profileRisk("paseo_creation_can_launch_agent")
				}
			}
			if cfg := filepath.Join(root, "config.json"); slices.Contains(entries, cfg) {
				meta, raw, e := fileImage(cfg, 64<<10)
				if e != nil {
					return nil, e
				}
				v, e := hostfs.DecodeJSON(raw)
				d, ok := v.(doc)
				agents, _ := d["agents"].(doc)
				if e != nil || !ok || d["plugins"] != nil || d["pluginsEnabled"] != nil && d["pluginsEnabled"] != false || agents["resumeOnStartup"] != nil {
					return nil, profileRisk("paseo_startup_plugin_or_resume")
				}
				files[cfg] = meta
			}
		}
		return p.seal(list)
	default:
		return nil, unproven
	}
	return doc{"consumer_v3": string(layout), "approved_directory_metadata": dirs, "metadata_files": files}, nil
}

// Only service recovery names and their parents participate. An idle
// project catalog or a completed command receipt cannot launch a thread.
func inactiveT3(ctx context.Context, tx *sql.Tx) error {
	for _, table := range []string{"projection_thread_sessions", "provider_session_runtime", "orchestration_v2_projection_provider_threads", "orchestration_v2_thread_launch_workflows", "pending_settle_scripts"} {
		var active bool
		if ok, e := plainTable(ctx, tx, table); e == nil && !ok && table == "pending_settle_scripts" {
			continue
		} else if e != nil || !ok {
			return unproven
		}
		if e := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+table+")").Scan(&active); e != nil || active {
			return unproven
		}
	}
	return nil
}

func cindyRoutes(root, target string, ids, entries []string, add func(string) error, files doc) error {
	private := filepath.Join(root, "codex-home")
	if add(private) != nil || !separateRoots(private, target) {
		return profileRisk("cindy_private_home_alias")
	}
	if _, e := plainID(filepath.Join(private, "state_5.sqlite")); e != nil && !errors.Is(e, os.ErrNotExist) {
		return profileRisk("cindy_private_database_alias")
	}
	owners := filepath.Join(root, "codex-accounts")
	if add(owners) != nil {
		return unproven
	}
	accounts, e := names(owners, 256)
	if e != nil {
		return e
	}
	routes := map[cindyThread]bool{}
	for _, account := range accounts {
		owner := filepath.Base(account)
		if !digestName.MatchString(owner) || add(account) != nil {
			return profileRisk("cindy_account_route_unverified")
		}
		dir := filepath.Join(account, "thread-index", "locations")
		if e := add(dir); errors.Is(e, os.ErrNotExist) {
			continue
		} else if e != nil {
			return e
		}
		for _, id := range ids {
			if !IsThreadID(id) {
				return unproven
			}
			path := filepath.Join(dir, id+".json")
			if _, e := observed(path, "file"); errors.Is(e, os.ErrNotExist) {
				continue
			}
			meta, b, e := fileImage(path, 64<<10)
			if e != nil {
				return profileRisk("cindy_selected_location_unreadable")
			}
			v, e := hostfs.DecodeJSON(b)
			d, _ := v.(doc)
			file := hostfs.Local(str(d["path"]))
			db := hostfs.Local(str(d["sqliteHome"]))
			if e != nil || d["threadId"] != id || file == "" || !strings.HasSuffix(file, "-"+id+".jsonl") || !separateRoots(target, filepath.Dir(file)) || !separateRoots(target, db) {
				return profileRisk("cindy_selected_location_or_repair_targets_native")
			}
			if _, e = plainID(file); e != nil {
				return profileRisk("cindy_selected_rollout_unverified")
			}
			if _, e = plainID(filepath.Join(db, "state_5.sqlite")); e != nil {
				return profileRisk("cindy_selected_sqlite_unverified")
			}
			routes[cindyThread{owner, id}] = true
			files[path] = meta
		}
	}
	for _, path := range entries {
		name := filepath.Base(path)
		if !cindyStoreName.MatchString(name) || !strings.HasSuffix(name, ".db") {
			continue
		}
		owner := legacy.CindyOwnerDigest(name)
		// A busy client can checkpoint unrelated sessions during the copy.
		// Retry only a failed read. Never retry a positive routing conflict.
		conflict := errors.New("unbound selected SDK session")
		var err error
		for range 3 {
			err = ReadOnlySQLite(root, path, func(ctx context.Context, tx *sql.Tx) error {
				for _, id := range ids {
					var linked bool
					if e := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sessions WHERE lower(agent_kind)='codex' AND lower(sdk_session_id)=?)", id).Scan(&linked); e != nil {
						return unproven
					}
					if linked && !routes[cindyThread{owner, id}] {
						return conflict
					}
				}
				return nil
			})
			if err == nil || errors.Is(err, conflict) {
				break
			}
		}
		if errors.Is(err, conflict) {
			return profileRisk("cindy_selected_sdk_missing_private_route")
		}
		if err != nil {
			return profileRisk("cindy_sdk_external_lookup_unverified")
		}
	}
	return nil
}

func validConsumer(root string, entry doc) bool {
	dirs, _ := entry["approved_directory_metadata"].([]any)
	files, _ := entry["metadata_files"].(doc)
	layout := profileLayout(str(entry["consumer_v3"]))
	if len(entry) != 3 || files == nil || len(dirs) < 2 || hostfs.Local(root) == "" {
		return false
	}
	switch layout {
	case t3Replica, paseoReplica:
		return len(dirs) == 2 && len(files) == 0 && filepath.Base(root) == map[profileLayout]string{t3Replica: "t3code-v2", paseoReplica: "Paseo"}[layout] && storageLeaf(root, dirs, "") == root
	case cindyLocal:
		if filepath.Base(root) != "CindyGlobal" || len(dirs) < 4 {
			return false
		}
		for i, raw := range dirs {
			d, _ := raw.(doc)
			path := str(d["path"])
			rel, e := filepath.Rel(root, path)
			if e != nil || i == 0 && path != root || i == 1 && path != filepath.Dir(root) || i > 1 && localHistoryMember(filepath.ToSlash(rel)) != protectedDir {
				return false
			}
		}
		for path, raw := range files {
			m, _ := raw.(doc)
			if layout.member(root, path) != 64<<10 || !digestName.MatchString(str(m["sha256"])) || m["file_id"] == nil {
				return false
			}
		}
		return true
	}
	return false
}

func (p *businessProfile) relevant(paths []string) []string {
	if !p.scoped {
		return paths
	}
	return slices.DeleteFunc(slices.Clone(paths), func(path string) bool {
		rel, e := filepath.Rel(p.root, path)
		return e == nil && filepath.IsLocal(rel) && !p.recoveryInput(filepath.ToSlash(rel))
	})
}

func (p *businessProfile) recoveryInput(rel string) bool {
	top, _, _ := strings.Cut(strings.ToLower(rel), "/")
	if p.layout == paseoService {
		switch top {
		case "agents", "agent-requests", "schedules", "agent-timelines", "server-id", "config.json", "creations", "plugins", "plugin-settings", "paseo.db", "paseo.db-wal", "paseo.db-journal":
			return true
		case "runtime":
			return rel == "runtime" || strings.HasPrefix(rel, "runtime/managed-processes")
		}
		return false
	}
	return top == "workflows" || rel == "userdata" || strings.HasPrefix(rel, "userdata/statev2.sqlite") || strings.HasPrefix(rel, "userdata/server-owner.sqlite") || strings.HasPrefix(rel, "userdata/imports")
}
