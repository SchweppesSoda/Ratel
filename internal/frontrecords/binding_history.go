package frontrecords

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"github.com/SchweppesSoda/Ratel/internal/t3binding"
)

func obj(raw any) doc        { d, _ := raw.(doc); return d }
func array(raw any) []any    { a, _ := raw.([]any); return a }
func sameJSON(a, b any) bool { return slices.Equal(python(a, true), python(b, true)) }

func oldBindings(p doc, client string) (evidence, frontBatch doc, err error) {
	bad := errors.New("unverified original action or batch binding")
	if p["schema_version"] != "larj.operation-plan.v1" || p["document_type"] != "operation_plan" {
		return nil, nil, bad
	}
	roots := map[string]string{}
	for _, raw := range array(p["storages"]) {
		d := obj(raw)
		id, root := text(d["storage_id"]), text(d["path"])
		if id == "" || hostfs.Local(root) == "" || roots[id] != "" {
			return nil, nil, bad
		}
		roots[id] = root
	}
	batches := map[string]doc{}
	for _, raw := range array(p["child_batches"]) {
		b := obj(raw)
		if b == nil {
			return nil, nil, bad
		}
		sid := text(b["storage_id"])
		if roots[sid] == "" || roots[sid] != text(b["location"]) {
			return nil, nil, bad
		}
		if _, e := legacy.ChildDocument(p, b); e != nil {
			return nil, nil, bad
		}
		for _, v := range array(b["action_ids"]) {
			id := text(v)
			if id == "" || batches[id] != nil {
				return nil, nil, bad
			}
			batches[id] = b
		}
	}
	actions := array(p["actions"])
	if len(actions) == 0 || len(actions) > 512 || len(actions) != len(batches) {
		return nil, nil, bad
	}
	natives := map[string]doc{}
	var required []any
	for _, v := range actions {
		a := obj(v)
		id := text(a["action_id"])
		batch := batches[id]
		delete(batches, id)
		kind := text(a["kind"])
		target, binding, impact := obj(a["target"]), obj(a["binding"]), obj(a["impact"])
		sid := text(target["storage_id"])
		root := roots[sid]
		if batch == nil || sid == "" || id == "" || root == "" || text(batch["storage_id"]) != sid || text(binding["storage_id"]) != sid || text(binding["action_id"]) != id || text(binding["thread_id"]) != text(target["thread_id"]) || text(batch["mutation_family"]) != kind || text(binding["kind"]) != kind || !sameJSON(binding["impact"], impact) {
			return nil, nil, bad
		}
		if kind != "delete_"+client+"_frontend" {
			natives[id] = doc{"id": text(target["thread_id"]), "kind": kind, "root": root, "binding": binding}
			continue
		}
		if evidence != nil {
			return nil, nil, bad
		}
		payload := obj(impact["external_action_payload"])
		var ok bool
		required, ok = payload["requires_action_ids"].([]any)
		if !ok {
			return nil, nil, bad
		}
		evidence = obj(payload[client+"_evidence"])
		frontBatch = batch
		if evidence == nil || text(evidence["schema_version"]) != "larj."+client+"-cleanup.v1" || text(evidence["root"]) != root || text(evidence["frontend_id"]) != text(target["thread_id"]) || text(obj(evidence["binding_manifest"])["profile_root"]) != root || text(obj(evidence["files"])["root"]) != root || text(impact["external_storage_root"]) != root {
			return nil, nil, bad
		}
	}
	if evidence == nil || len(natives) != len(required) || !sameJSON(required, sorted(natives)) {
		return nil, nil, bad
	}
	key := "thread_ids"
	if client == "paseo" {
		key = "agent_ids"
	}
	selected := array(evidence["selected_"+key])
	idsJSON, marshalErr := json.Marshal(selected)
	if marshalErr != nil || len(selected) == 0 || len(selected) > 20000 ||
		!sameJSON(selected, obj(evidence["files"])[key]) ||
		text(evidence["frontend_id"]) != client+":"+sha(idsJSON)[:24] {
		return nil, nil, bad
	}
	selectedSet := map[string]bool{}
	for _, item := range selected {
		id := text(item)
		if !validID.MatchString(id) || selectedSet[id] {
			return nil, nil, bad
		}
		selectedSet[id] = true
	}
	requested := array(obj(p["scope"])["record_ids"])
	if len(requested) == 0 || !sameJSON(requested, evidence["selectors"]) {
		return nil, nil, bad
	}
	for _, id := range requested {
		if !selectedSet[strings.TrimPrefix(text(id), client+":")] {
			return nil, nil, bad
		}
	}
	stores := array(obj(evidence["binding_manifest"])["native_stores"])
	idKey := strings.TrimSuffix(key, "s")
	byID := map[string]doc{}
	for _, raw := range stores {
		s := obj(raw)
		id := text(s[idKey])
		if id == "" || byID[id] != nil {
			return nil, nil, bad
		}
		byID[id] = s
	}
	if len(stores) != 0 {
		for id := range selectedSet {
			if byID[id] == nil {
				return nil, nil, bad
			}
		}
	}
	targets := map[string]bool{}
	for _, item := range array(evidence["native_targets"]) {
		t := obj(item)
		b := obj(t["binding"])
		id := text(b[idKey])
		if !selectedSet[id] || !sameJSON(byID[id], b) ||
			text(b["engine"]) == "" || text(t["engine"]) != text(b["engine"]) || text(t["root"]) != text(b["root"]) {
			return nil, nil, bad
		}
		for _, a := range array(t["action_ids"]) {
			id := text(a)
			n := natives[id]
			if n == nil || targets[id] || text(n["root"]) != text(t["root"]) {
				return nil, nil, bad
			}
			targets[id] = true
		}
	}
	if len(targets) != len(natives) {
		return nil, nil, bad
	}
	for _, v := range array(evidence["native_actions"]) {
		a := obj(v)
		id := text(a["action_id"])
		n := natives[id]
		delete(natives, id)
		if n == nil || text(n["id"]) != text(a["thread_id"]) || text(n["kind"]) != text(a["kind"]) || text(n["root"]) != text(a[client+"_native_root"]) {
			return nil, nil, bad
		}
		for _, k := range []string{"storage_id", "snapshot_fingerprint", "observation_ids", "affected_thread_ids", "capability"} {
			if !sameJSON(a[k], obj(n["binding"])[k]) {
				return nil, nil, bad
			}
		}
	}
	if len(natives) != 0 {
		return nil, nil, bad
	}
	return evidence, frontBatch, nil
}

func observeOldFrontend(client string, ev doc) ([]doc, error) {
	root := text(ev["root"])
	life := obj(ev["lifecycle"])
	files := obj(ev["files"])
	key, ownerRel := "server_id_file", "server-id"
	if client == "t3code" {
		key, ownerRel = "environment_file", "userdata/environment-id"
	}
	owner := obj(life[key])
	path := filepath.Join(root, filepath.FromSlash(ownerRel))
	id, ok := fileIdentity(path, "file")
	raw, err := ordinaryBytes(path, 256)
	if !ok || err != nil || text(owner["path"]) != ownerRel || sha(raw) != text(owner["sha256"]) || !sameJSON(id, owner["identity"]) {
		return nil, errors.New("original owner or file identity unavailable")
	}
	if client == "t3code" {
		d := obj(files["database"])
		rel := "userdata/statev2.sqlite"
		if text(d["root"]) != root || text(d["relative"]) != rel {
			return nil, errors.New("original T3 database is unbound")
		}
		path = filepath.Join(root, filepath.FromSlash(rel))
		id, ok = fileIdentity(path, "file")
		state := "unverified"
		if ok && sameJSON(id, d["identity"]) {
			h, e := qualifiedLogicalDigest(root, path, t3binding.QualifyInventory)
			end, ok := fileIdentity(path, "file")
			if e == nil && ok && sameJSON(end, id) {
				switch h {
				case text(d["before_sha256"]):
					state = "before"
				case text(d["after_sha256"]):
					state = "after"
				case text(d["staged_sha256"]):
					state = "staged"
				default:
					state = "changed"
				}
			}
		}
		return []doc{{"path": path, "state": state}}, nil
	}
	out := []doc{}
	items := array(files["files"])
	if len(items) == 0 || len(items) > 20000 {
		return nil, errors.New("original Paseo files unverified")
	}
	for _, x := range items {
		f := obj(x)
		before := obj(f["before"])
		rel := text(before["path"])
		if !filepath.IsLocal(rel) || strings.Contains(rel, "\\") || strings.Contains(rel, ":") || filepath.ToSlash(filepath.Clean(rel)) != rel {
			return nil, errors.New("original Paseo path unverified")
		}
		name := filepath.Join(root, filepath.FromSlash(rel))
		v := hostfs.NewProbe().Inspect(name, "original registry member", "file")
		state := "unverified"
		if v.Status == "missing" && f["after_sha256"] == nil {
			state = "absent"
		}
		if v.Info != nil {
			now, e := boundFile(name)
			if e == nil {
				state = "changed"
				if sameJSON(now["identity"], before["identity"]) && text(now["sha256"]) == text(before["sha256"]) {
					state = "before"
				} else if text(now["sha256"]) == text(f["after_sha256"]) && text(f["after_sha256"]) != text(before["sha256"]) {
					state = "after_bytes"
				}
			}
		}
		out = append(out, doc{"path": name, "state": state})
	}
	return out, nil
}

func offlineHistory(p doc, opts options, verb, path string) (any, int, bool) {
	client := text(obj(p["scope"])["client"])
	found := false
	for _, x := range array(p["actions"]) {
		if obj(x)["kind"] == "delete_"+client+"_frontend" {
			found = true
		}
	}
	if !found {
		return nil, 0, false
	}
	id, hash := text(p["operation_id"]), text(p["plan_sha256"])
	cmd := "operation"
	if verb == "apply" {
		cmd = "delete"
	}
	result := doc{"command": cmd, "subcommand": verb, "schema_version": "larj.operation-result.v1", "document_type": "operation_result", "operation_id": id, "plan_sha256": hash, "goal_status": "blocked", "goal_satisfied": false, "modified": false, "mutation_started": false}
	fail := func(reason string, rc int) (any, int, bool) {
		result["blockers"] = []doc{previewBlock(client+"_offline_operation_unverified", reason)}
		return result, rc, true
	}
	if id != last(opts, "operation_id") {
		return fail("original operation ID mismatch", 3)
	}
	ev, b, e := oldBindings(p, client)
	if e != nil {
		return fail(e.Error(), 1)
	}
	v, rc := legacy.Run([]string{"operation", "status"}, options{"operation_id": {id}, "plan": {path}})
	h := obj(v)
	if h["plan_sha256"] != hash {
		return fail("original journal unavailable", 1)
	}
	for _, key := range []string{"modified", "mutation_started", "batches"} {
		if val, ok := h[key]; ok {
			result[key] = val
		}
	}
	result["historical_goal_status"] = h["goal_status"]
	if verb == "status" {
		for _, key := range []string{"goal_status", "goal_satisfied", "blockers"} {
			result[key] = h[key]
		}
		return result, rc, true
	}
	if verb == "apply" {
		if hash != last(opts, "authorized_plan_sha256") {
			return fail("original approval mismatch", 3)
		}
		return fail("original offline writer ownership is unverified", 3)
	}
	child, e := legacy.ChildDocument(p, b)
	if e == nil {
		observe := func() (e error) {
			var seen []doc
			seen, e = observeOldFrontend(client, ev)
			if e == nil {
				result["frontend_observations"] = seen
			}
			return e
		}
		root := text(b["location"])
		cid, ch := text(child["operation_id"]), text(child["plan_sha256"])
		if h["mutation_started"] == true {
			e = legacy.WithObservedBatch(root, cid, ch, func(legacy.BatchJournal) error { return observe() })
		} else {
			e = observe()
		}
	}
	result["goal_status"] = "unknown"
	if e != nil {
		return fail(e.Error(), 1)
	}
	return fail("The frozen frontend files and original child journals do not establish the complete native and frontend outcome.", 1)
}
