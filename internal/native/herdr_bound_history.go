package native

import (
	"encoding/hex"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

// A physical store id was not part of a v1 Herdr native target. Files and
// directories that actually carried an identity are verified independently.
func hbHistoryEvidence(p doc) (doc, error) {
	if p["schema_version"] != "larj.operation-plan.v1" || p["document_type"] != "operation_plan" {
		return nil, hbErr("historical_plan_schema_unverified")
	}
	roots := map[string]string{}
	for _, raw := range hbArray(p["storages"]) {
		s := hbObj(raw)
		sid, root := str(s["storage_id"]), str(s["path"])
		if hostfs.Local(root) == "" || sid != "storage-"+sha([]byte(root))[:16] || roots[sid] != "" {
			return nil, hbErr("historical_storage_binding_unverified")
		}
		roots[sid] = root
	}
	approved := map[string]doc{}
	for _, raw := range hbArray(p["child_batches"]) {
		b := hbObj(raw)
		if loc := str(b["location"]); loc == "" || loc != roots[str(b["storage_id"])] {
			return nil, hbErr("historical_child_location_unverified")
		}
		if _, e := legacy.ChildDocument(p, b); e != nil {
			return nil, hbErr("historical_child_unverified")
		}
		for _, x := range hbArray(b["action_ids"]) {
			id := str(x)
			if id == "" || approved[id] != nil {
				return nil, hbErr("historical_action_set_unverified")
			}
			approved[id] = b
		}
	}
	var ev doc
	nativeActions := map[string]doc{}
	for _, raw := range hbArray(p["actions"]) {
		a := hbObj(raw)
		id := str(a["action_id"])
		batch := approved[id]
		binding := hbObj(a["binding"])
		target := hbObj(a["target"])
		impact := hbObj(a["impact"])
		if batch == nil || binding["action_id"] != id || batch["storage_id"] != str(target["storage_id"]) || binding["storage_id"] != str(target["storage_id"]) ||
			binding["thread_id"] != str(target["thread_id"]) || batch["mutation_family"] != str(a["kind"]) || binding["kind"] != str(a["kind"]) {
			return nil, hbErr("historical_action_set_unverified")
		}
		delete(approved, id)
		if !hbEqual(hbObj(a["binding"])["impact"], a["impact"]) {
			return nil, hbErr("historical_action_set_unverified")
		}
		switch a["kind"] {
		case "delete_herdr_frontend":
			if ev != nil {
				return nil, hbErr("historical_action_set_unverified")
			}
			ev = hbObj(hbObj(hbObj(a["impact"])["external_action_payload"])["herdr_evidence"])
			root := str(ev["root"])
			raw, er := legacy.CanonicalJSON(ev)
			hid := "delete_herdr_frontend:" + hash([]any{root, hbObj(ev["files"])["bindings"]})[:32]
			if er != nil || hid != id || sha(raw) != str(a["snapshot_fingerprint"]) || binding["snapshot_fingerprint"] != a["snapshot_fingerprint"] ||
				root == "" || root != str(batch["location"]) || impact["owner_client"] != "herdr" || impact["owner_process_root"] != root ||
				impact["resource_path"] != root || impact["external_storage_root"] != root || str(target["thread_id"]) != str(ev["frontend_id"]) {
				return nil, hbErr("historical_frontend_root_unverified")
			}
		case "delete_conversation", "delete_pi_session", "delete_claude_session":
			nativeActions[id] = doc{"root": batch["location"], "kind": a["kind"], "native_id": target["thread_id"]}
		default:
			return nil, hbErr("historical_action_set_unverified")
		}
	}
	f := hbObj(ev["files"])
	m := hbObj(ev["binding_manifest"])
	if len(approved) != 0 || ev["schema_version"] != "larj.herdr-cleanup.v1" || f["schema_version"] != "larj.herdr-files.v1" || f["root"] != str(ev["root"]) || m["profile_root"] != str(ev["root"]) ||
		hostfs.Local(str(ev["root"])) == "" || !hbEqual(hbObj(p["scope"])["record_ids"], ev["selectors"]) {
		return nil, hbErr("historical_scope_unverified")
	}
	b, e := legacy.CanonicalJSON(m)
	if e != nil {
		return nil, e
	}
	if _, e = parseHerdrManifest(b); e != nil {
		return nil, e
	}
	if err := hbLegacyPaths(m, ev); err != nil {
		return nil, err
	}
	if err := hbLegacyBindings(ev, nativeActions); err != nil {
		return nil, err
	}
	return ev, nil
}

// Validate paths using the original Herdr sources() grammar, before passing
// a historical parent to a journal reader or enumerating its frontend files.
func hbLegacyPaths(m, ev doc) error {
	life := hbObj(ev["lifecycle"])
	bins := hbArray(life["binaries"])
	paths := hbArray(m["runtime_binaries"])
	if life["schema_version"] != "larj.herdr-lifecycle.windows.v1" || len(paths) == 0 || len(bins) != len(paths) {
		return hbErr("historical_runtime_binding_unverified")
	}
	for i, raw := range bins {
		bin := hbObj(raw)
		root := str(bin["root"])
		file := hbObj(bin["file"])
		name := str(file["path"])
		sum, err := hex.DecodeString(str(file["sha256"]))
		if hostfs.Local(root) == "" || !filepath.IsLocal(name) || name == "." || filepath.Base(name) != name ||
			!hbPathEqual(filepath.Join(root, name), str(paths[i])) || len(hbArray(file["identity"])) != 2 || err != nil || len(sum) != 32 {
			return hbErr("historical_runtime_binding_unverified")
		}
	}
	f := hbObj(ev["files"])
	seens := map[string]bool{}
	for _, raw := range hbArray(f["observations"]) {
		o := hbObj(raw)
		rel := str(o["path"])
		if seens[rel] {
			return hbErr("historical_file_path_unverified")
		}
		seens[rel] = true
		if rel == "sessions" {
			for _, entry := range hbArray(o["entries"]) {
				if !validSession(str(entry)) {
					return hbErr("historical_file_path_unverified")
				}
			}
			continue
		}
		_, name, ok := hbSourceName(rel)
		if !ok {
			return hbErr("historical_file_path_unverified")
		}
		switch name {
		case "session.json", "session.json.tmp", "session-history.json", "session-history.json.tmp":
			if o["absent"] != true {
				return hbErr("historical_file_path_unverified")
			}
		case "session-snapshots", "session-backups":
			for _, entry := range hbArray(o["entries"]) {
				if !recoveryName.MatchString(str(entry)) {
					return hbErr("historical_file_path_unverified")
				}
			}
		default:
			return hbErr("historical_file_path_unverified")
		}
	}
	for _, raw := range hbArray(f["files"]) {
		item := hbObj(raw)
		name := str(hbObj(item["before"])["path"])
		session, rel, ok := hbSourceName(name)
		if !ok || session != str(item["session"]) || seens[name] {
			return hbErr("historical_file_path_unverified")
		}
		seens[name] = true
		role := "snapshot"
		switch rel {
		case "session.json", "session.json.tmp":
		case "session-history.json", "session-history.json.tmp":
			role = "history"
		default:
			dir, child, cut := strings.Cut(rel, "/")
			if !cut || (dir != "session-snapshots" && dir != "session-backups") || !recoveryName.MatchString(child) {
				return hbErr("historical_file_path_unverified")
			}
		}
		if role != str(item["role"]) {
			return hbErr("historical_file_path_unverified")
		}
	}
	return nil
}

func hbSourceName(rel string) (string, string, bool) {
	n := filepath.FromSlash(rel)
	if !filepath.IsLocal(n) || n == "." || strings.Contains(rel, "\\") || filepath.ToSlash(filepath.Clean(n)) != rel {
		return "", "", false
	}
	if strings.HasPrefix(rel, "sessions/") {
		parts := strings.SplitN(rel, "/", 3)
		if len(parts) != 3 || !validSession(parts[1]) {
			return "", "", false
		}
		return parts[1], parts[2], true
	}
	return "default", rel, true
}

func hbLegacyBindings(ev doc, actions map[string]doc) error {
	m := hbObj(ev["binding_manifest"])
	files := hbObj(ev["files"])
	root := str(ev["root"])
	registered := map[string]doc{}
	for _, v := range hbArray(m["native_stores"]) {
		b := hbObj(v)
		raw, _ := legacy.CanonicalJSON(b)
		registered[string(raw)] = b
	}
	targets := map[[2]string]map[string]bool{}
	for _, raw := range hbArray(ev["native_targets"]) {
		t := hbObj(raw)
		b := hbObj(t["binding"])
		wire, _ := legacy.CanonicalJSON(b)
		engine, home := str(t["engine"]), str(t["root"])
		if registered[string(wire)] == nil || engine != str(b["engine"]) || !hbPathEqual(home, str(b["root"])) || len(hbArray(t["ids"])) == 0 {
			return hbErr("historical_native_target_unverified")
		}
		key := [2]string{engine, legacy.PathSpelling(home)}
		if targets[key] != nil {
			return hbErr("historical_native_target_unverified")
		}
		ids := map[string]bool{}
		for _, x := range hbArray(t["ids"]) {
			s := str(x)
			if s == "" || ids[s] {
				return hbErr("historical_record_binding_unverified")
			}
			ids[s] = true
		}
		for _, x := range hbArray(t["action_ids"]) {
			a := actions[str(x)]
			want := map[string]string{"codex": "delete_conversation", "claude": "delete_claude_session", "pi": "delete_pi_session"}[engine]
			if a == nil || !hbPathEqual(str(a["root"]), home) || a["kind"] != want || !ids[str(a["native_id"])] {
				return hbErr("historical_native_action_binding_unverified")
			}
			delete(actions, str(x))
		}
		targets[key] = ids
	}
	if len(actions) != 0 || len(targets) == 0 {
		return hbErr("historical_native_action_binding_unverified")
	}
	known := map[string]bool{}
	locs := map[string]bool{}
	type bindingKey struct{ session, engine, root, value string }
	bound := map[bindingKey]string{}
	for _, x := range hbArray(files["bindings"]) {
		v := hbObj(x)
		k := bindingKey{str(v["session"]), str(v["engine"]), legacy.PathSpelling(str(v["native_root"])), str(v["value"])}
		kind := str(v["kind"])
		if (kind != "id" && kind != "path") || bound[k] != "" || !targets[[2]string{k.engine, k.root}][k.value] && kind == "id" {
			return hbErr("historical_record_binding_unverified")
		}
		bound[k] = kind
	}
	used := map[bindingKey]bool{}
	for _, r := range hbArray(files["files"]) {
		f := hbObj(r)
		before := hbObj(f["before"])
		rel := str(before["path"])
		n := filepath.FromSlash(rel)
		if n == "." || !filepath.IsLocal(n) || filepath.ToSlash(filepath.Clean(n)) != rel || strings.Contains(rel, "\\") || known[rel] {
			return hbErr("historical_file_path_unverified")
		}
		known[rel] = true
		for _, c := range hbArray(f["owned"]) {
			v := hbArray(c)
			if len(v) != 3 {
				return hbErr("historical_pane_binding_unverified")
			}
			loc := "workspaces/" + canonical(v[0]) + "/tabs/" + canonical(v[1]) + "/panes/" + canonical(v[2]) + "/agent_session"
			locs[rel+"\x00"+str(f["session"])+"\x00"+loc] = true
		}
	}
	if len(locs) == 0 {
		return hbErr("historical_pane_binding_unverified")
	}
	for _, raw := range hbArray(ev["references"]) {
		r := hbObj(raw)
		record := hbObj(r["native_record"])
		s := hbObj(record["store"])
		engine := str(r["engine"])
		id := str(r["native_id"])
		src := str(r["source"])
		rel, e := filepath.Rel(root, src)
		if e != nil || !filepath.IsLocal(rel) || !known[filepath.ToSlash(rel)] || r["client"] != "herdr" || r["evidence_complete"] != true || r["host"] != "local" || r["path_namespace"] != "local" || !targets[[2]string{engine, legacy.PathSpelling(str(s["canonical_path"]))}][id] {
			return hbErr("historical_reference_unverified")
		}
		session, _, _ := strings.Cut(str(r["frontend_id"]), "/")
		bkey := bindingKey{session, engine, legacy.PathSpelling(str(s["canonical_path"])), str(r["opaque_native_locator"])}
		kind := bound[bkey]
		if kind == "" || record["record_id"] != id || s["backend"] != engine ||
			(kind == "id" && bkey.value != id) || (kind == "path" && (engine != "pi" || bkey.value != str(record["path"]))) {
			return hbErr("historical_reference_unverified")
		}
		used[bkey] = true
		key := filepath.ToSlash(rel) + "\x00" + session + "\x00" + str(r["source_locator"])
		if !locs[key] {
			return hbErr("historical_reference_unverified")
		}
		delete(locs, key)
	}
	if len(locs) != 0 || len(bound) != len(used) {
		return hbErr("historical_reference_unverified")
	}
	return nil
}
func hbPathEqual(a, b string) bool {
	return hostfs.Local(a) != "" && hostfs.Local(b) != "" && legacy.PathSpelling(filepath.Clean(a)) == legacy.PathSpelling(filepath.Clean(b))
}
func hbLegacySources(e doc) (doc, error) {
	root := str(e["root"])
	files := hbObj(e["files"])
	current, err := herdrFiles(root)
	if err != nil {
		return nil, err
	}
	available := map[string]herdrFile{}
	for _, src := range current {
		rel, x := filepath.Rel(root, src.path)
		if x != nil {
			return nil, x
		}
		available[filepath.ToSlash(rel)] = src
	}
	rows := []doc{}
	states := map[string]int{}
	membership := true
	for _, raw := range hbArray(files["files"]) {
		f := hbObj(raw)
		before := hbObj(f["before"])
		rel := str(before["path"])
		src, ok := available[rel]
		r := doc{"path": rel, "session": f["session"], "role": f["role"], "state": "unverified", "original_file_identity": false}
		if ok {
			delete(available, rel)
			if f["role"] == src.role && f["session"] == src.session {
				v, _, x := hbFile(src.path, 16<<20, false)
				if x == nil && hbEqual(v["identity"], before["identity"]) && hbEqual(v["mode"], before["mode"]) {
					r["original_file_identity"] = true
					isBefore := v["sha256"] == before["sha256"] && hbEqual(v["size"], before["size"]) && hbEqual(v["mtime_ns"], before["mtime_ns"])
					isAfter := v["sha256"] == f["after_sha256"] && hbEqual(v["size"], f["after_size"])
					switch {
					case isBefore && isAfter:
						r["state"] = "unchanged_in_both"
					case isBefore:
						r["state"] = "before"
					case isAfter && before["sha256"] != f["after_sha256"]:
						r["state"] = "after"
					default:
						r["state"] = "changed"
					}
				}
			}
		} else {
			membership = false
		}
		rows = append(rows, r)
		states[str(r["state"])]++
	}
	// Derive paths from the closed, bounded Herdr filenames and directories.
	// Historic manifests cannot supply arbitrary read locations.
	for _, raw := range hbArray(files["observations"]) {
		o := hbObj(raw)
		rel := str(o["path"])
		n := filepath.FromSlash(rel)
		if n == "." || rel == "" || strings.Contains(rel, "\\") || !filepath.IsLocal(n) || filepath.ToSlash(filepath.Clean(n)) != rel {
			return nil, hbErr("historical_path_unverified")
		}
		full := filepath.Join(root, n)
		if o["absent"] == true {
			if hostfs.NewProbe().Entry(full).Status != "missing" {
				membership = false
			}
			continue
		}
		id, x := hbDirID(full)
		if x != nil || !hbEqual(id, o["identity"]) {
			membership = false
			continue
		}
		entries, x := names(full, 4096)
		if x != nil {
			membership = false
			continue
		}
		actual := []string{}
		for _, p := range entries {
			actual = append(actual, filepath.Base(p))
		}
		slices.Sort(actual)
		if !hbEqual(o["entries"], actual) {
			membership = false
		}
	}
	return doc{"files": rows, "states": states, "source_membership_matches": membership && len(available) == 0, "additional_sources": keys(available)}, nil
}
func hbHistorical(command, verb string, o options, path string, p doc) (any, int, bool) {
	id := str(p["operation_id"])
	r := hbBase(command, verb, id)
	r["plan_sha256"], r["plan_path"], r["scope"] = p["plan_sha256"], path, p["scope"]
	if val(o, "operation_id") != id || !hbOptions(o, "delete_action operation_id plan authorized_plan_sha256 clients_closed verify_timeout timeout") {
		return hbFail(r, "herdr_approval_mismatch", false)
	}
	ev, e := hbHistoryEvidence(p)
	if e != nil {
		return hbFail(r, e.Error(), true)
	}
	history, rc := legacy.Run([]string{"operation", "status"}, options{"operation_id": {id}, "plan": {path}})
	status := hbObj(history)
	if status["plan_sha256"] != p["plan_sha256"] {
		return hbFail(r, "herdr_historical_journal_unverified", true)
	}
	for _, k := range []string{"modified", "mutation_started", "batches"} {
		if v, ok := status[k]; ok {
			r[k] = v
		}
	}
	if status["goal_status"] == "unknown" {
		for _, x := range hbArray(p["child_batches"]) {
			b := hbObj(x)
			child, e := legacy.ChildDocument(p, b)
			if e == nil {
				m, t := legacy.ContendedBatchFacts(str(b["location"]), str(child["operation_id"]), str(child["plan_sha256"]))
				r["modified"] = r["modified"] == true || m
				r["mutation_started"] = r["mutation_started"] == true || t
			}
		}
	}
	r["historical_goal_status"] = status["goal_status"]
	if verb == "status" {
		r["goal_status"], r["goal_satisfied"], r["blockers"] = status["goal_status"], status["goal_satisfied"], status["blockers"]
		r["verification_scope"] = "historical_child_journals"
		return r, rc, true
	}
	if verb == "apply" {
		if val(o, "authorized_plan_sha256") != p["plan_sha256"] {
			return hbFail(r, "herdr_approval_mismatch", false)
		}
		return hbFail(r, hbWriteBlock, false)
	}
	seen, e := hbLegacySources(ev)
	if e != nil {
		return hbFail(r, e.Error(), true)
	}
	r["frontend_observation"] = seen
	again, e := hbLegacySources(ev)
	if e != nil || !hbEqual(seen, again) {
		return hbFail(r, "herdr_historical_sources_changed_during_read", true)
	}
	r["native_root_identity_in_approval"] = false
	r["verification_scope"] = "current_frozen_frontend_files_and_historical_child_journals"
	// The manifest can name contextual stores or executables that did not
	// participate in any child. v1 never recorded the native root identity.
	// Opening those paths cannot demonstrate completion under that approval.
	return hbFail(r, "herdr_historical_native_root_identity_unrecorded", true)
}
