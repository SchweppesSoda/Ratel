package herdrrecords

import (
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

const (
	profileTime   = 2 * time.Second
	endpointTime  = 350 * time.Millisecond
	profileBytes  = 8 << 20
	snapshotBytes = 2 << 20
	pongBytes     = 16 << 10
)

func emptyLiveRow(raw, name string) doc {
	return doc{"session_name": name, "endpoint": raw, "scope": "session", "probe_complete": false,
		"server_active": nil, "protocol": nil, "version": nil, "detached_daemon_observed": nil,
		"detached_observation_source": nil, "observed_at": nil, "endpoint_generation_observation": nil,
		"generation_atomic": false, "counts": doc{}, "pane_states": []doc{}, "errors": []string{},
		"reference_values_match": nil, "pane_identity_mapping": "unproven", "live_reference_count": nil}
}

func probeLive(row doc, raw string, profileDeadline time.Time, remaining *int) *liveGraph {
	maximum := min(snapshotBytes, *remaining-pongBytes)
	attempted := false
	fail := func(code string) *liveGraph {
		if attempted {
			*remaining -= pongBytes + maximum
		}
		row["errors"] = []string{code}
		return nil
	}
	deadline := time.Now().Add(endpointTime)
	if profileDeadline.Before(deadline) {
		deadline = profileDeadline
	}
	if maximum <= 0 || !time.Now().Before(deadline) {
		return fail("live_profile_budget_exhausted")
	}
	bound, err := currentGeneration(raw)
	if err != nil {
		return fail(err.Error())
	}
	attempted = true
	pong, pingSize, err := metadataRequest(raw, "ping", deadline, pongBytes, bound)
	if err != nil {
		return fail(err.Error())
	}
	version, code := protocolVersion(pong, "pong")
	if code != "" {
		return fail(code)
	}
	row["server_active"] = true
	row["protocol"] = 22
	row["version"] = version
	row["endpoint_generation_observation"] = bound.key
	row["observed_at"] = time.Now().UTC().Format("2006-01-02T15:04:05.000000+00:00")
	if caps := pong["capabilities"]; caps != nil {
		m, ok := caps.(doc)
		if !ok {
			return fail("live_capabilities_invalid")
		}
		if v := m["detached_server_daemon"]; v != nil {
			flag, ok := v.(bool)
			if !ok {
				return fail("live_detached_daemon_invalid")
			}
			row["detached_daemon_observed"] = flag
			row["detached_observation_source"] = "pong_startup_self_report"
		}
	}
	envelope, snapshotSize, err := metadataRequest(raw, "session.snapshot", deadline, maximum, bound)
	if err != nil {
		return fail(err.Error())
	}
	snapshot, ok := envelope["snapshot"].(doc)
	if envelope["type"] != "session_snapshot" || !ok {
		return fail("live_snapshot_shape_invalid")
	}
	snapshot["type"] = "session_snapshot"
	newVersion, code := protocolVersion(snapshot, "session_snapshot")
	if code != "" {
		return fail(code)
	}
	if newVersion != version {
		return fail("live_version_changed")
	}
	g := &liveGraph{counts: map[string]int{}, states: []doc{}, errors: []string{}}
	if code = g.qualify(snapshot); code != "" {
		g.errors = unique(g.errors, code)
	}
	if now, err := currentGeneration(raw); err != nil || now != bound {
		return fail("live_endpoint_changed")
	}
	if !time.Now().Before(deadline) {
		return fail("live_timeout")
	}
	*remaining -= pingSize + snapshotSize
	row["counts"] = g.counts
	row["pane_states"] = g.states
	row["errors"] = g.errors
	row["probe_complete"] = len(g.errors) == 0
	row["live_reference_count"] = len(g.refs)
	return g
}

// A Windows named pipe uses Herdr's original locator, including the choice of
// separators. Use the normalized filesystem path only to qualify its marker.
func rawJoin(base, name string) string {
	if strings.HasSuffix(base, "/") || runtime.GOOS == "windows" && strings.HasSuffix(base, "\\") {
		return base + name
	}
	return base + string(os.PathSeparator) + name
}
func rawRootFor(root string, options map[string][]string) string {
	for _, v := range options["herdr_root"] {
		if hostfs.Local(v) == root {
			return v
		}
	}
	name := filepath.Base(root)
	if x, ok := os.LookupEnv("XDG_CONFIG_HOME"); ok {
		return rawJoin(x, name)
	}
	if runtime.GOOS == "windows" {
		if x := last(options, "appdata"); x != "" {
			return rawJoin(x, name)
		}
		if x, ok := os.LookupEnv("APPDATA"); ok {
			return rawJoin(x, name)
		}
		if x, ok := os.LookupEnv("USERPROFILE"); ok {
			return rawJoin(rawJoin(rawJoin(x, "AppData"), "Roaming"), name)
		}
	}
	if x, ok := os.LookupEnv("HOME"); ok {
		return rawJoin(x, ".config/"+name)
	}
	return rawJoin(os.TempDir(), name)
}

func (i *inventory) inspect(root string, sessions []persistedSession, start int, rawRoot string) {
	deadline, remaining := time.Now().Add(profileTime), profileBytes
	rows := []doc{}
	allProbes := len(sessions) > 0
	var clientsClosed any
	for _, s := range sessions {
		dir := rawRoot
		if s.name != "default" {
			dir = rawJoin(rawJoin(rawRoot, "sessions"), s.name)
		}
		raw := rawJoin(dir, "herdr.sock")
		endpoint := filepath.Join(s.dir, "herdr.sock")
		row := emptyLiveRow(raw, s.name)
		row["persisted_current_reference_count"] = s.count
		var live *liveGraph
		if _, overridden := os.LookupEnv("HERDR_SOCKET_PATH"); s.name == "default" && overridden {
			row["errors"] = []string{"live_socket_override_not_covered"}
		} else {
			live = probeLive(row, raw, deadline, &remaining)
		}
		if live != nil && len(live.refs) > 0 {
			can, err := legacy.PhysicalPath(endpoint)
			if err != nil {
				row["errors"] = []string{"live_endpoint_changed"}
				row["probe_complete"] = false
				row["live_reference_count"] = nil
				row["counts"] = doc{}
				row["pane_states"] = []doc{}
				live = nil
			} else {
				for _, a := range live.refs {
					i.refs = append(i.refs, sourceRef{root: root, source: endpoint, canonical: can, session: s.name, role: "current", item: a, complete: a.supported && len(live.errors) == 0, liveNamespace: raw})
				}
			}
		}
		for _, c := range row["errors"].([]string) {
			i.issue(root, endpoint, c, true)
		}
		if live != nil && len(live.errors) == 0 {
			currentFile := filepath.Join(s.dir, "session.json")
			currentOK := true
			for _, d := range i.errors[start:] {
				if d["source"] == currentFile && d["blocks_inventory"] == true {
					currentOK = false
					break
				}
			}
			if currentOK {
				old, new := map[[4]string]int{}, map[[4]string]int{}
				for _, r := range i.refs {
					if r.source == currentFile && r.role == "current" {
						old[valueKey(r.item)]++
					}
				}
				for _, r := range live.refs {
					new[valueKey(r)]++
				}
				match := maps.Equal(old, new)
				row["reference_values_match"] = match
				if !match {
					i.issue(root, endpoint, "live_persisted_reference_values_differ", true)
				}
			}
		}
		if row["server_active"] == true {
			clientsClosed = false
		}
		if row["probe_complete"] != true {
			allProbes = false
		}
		rows = append(rows, row)
	}
	codes := []string{}
	metadataComplete := true
	for _, d := range i.errors[start:] {
		codes = unique(codes, text(d["message"]))
		if d["blocks_inventory"] == true {
			metadataComplete = false
		}
	}
	var owner any
	if root != "" {
		owner = root
	}
	i.owners[root] = doc{"owner_client": "herdr", "owner_process_root": owner, "check_mode": "json_api_metadata", "probe_source": "herdr_protocol22",
		"probe_complete": allProbes, "coverage_complete": false, "metadata_scope": "persisted_and_live", "metadata_complete": metadataComplete,
		"attached_clients": nil, "clients_closed": clientsClosed, "coverage": doc{"scope": "profile_sessions", "endpoint_namespace": "known_original_spelling",
			"other_runtime_writers": "not_proven", "native_store_ownership": "unproven", "persisted_live_pane_mapping": "unproven"}, "errors": codes, "sessions": rows}
}
