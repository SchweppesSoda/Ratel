package records

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

var claudeDomains = append([]string{"projects"}, auxDomains...)

func claudeRuntime(o options, f doc) (doc, error) {
	bin := stringAt(f, "claude_bin")
	objects := asObject(f["objects"])
	if arg(o, "client") == "t3code" {
		path := filepath.Join(stringAt(f, "profile"), "userdata", "settings.json")
		info, ok, err := observe(path, "file")
		if err != nil || !ok {
			return nil, errors.New("Claude provider settings unavailable")
		}
		raw, err := hostfs.ReadMetadata(path, info, 4<<20)
		if err != nil || checksumText(string(raw)) != asObject(objects[path])["sha256"] {
			return nil, errors.New("Claude provider settings changed")
		}
		value, err := hostfs.DecodeJSON(raw)
		if err != nil {
			return nil, err
		}
		for _, v := range asObject(asObject(value)["providerInstances"]) {
			item := asObject(v)
			if item["driver"] != "claudeAgent" {
				continue
			}
			path := stringAt(asObject(item["config"]), "binaryPath")
			actual, e := legacy.PhysicalPath(hostfs.Local(path))
			if e != nil || bin != "" && actual != bin {
				return nil, errors.New("ambiguous Claude executable")
			}
			bin = actual
		}
	}
	if bin == "" || hostfs.Local(bin) != bin || len(o["claude_bin"]) > 1 || len(o["claude_bin"]) == 1 && norm(arg(o, "claude_bin")) != norm(bin) {
		return nil, errors.New("Claude executable differs from the bound provider")
	}
	if item := asObject(objects[bin]); item != nil {
		if len(stringAt(item, "sha256")) != 64 || item["directory"] != false {
			return nil, errors.New("Claude binary evidence incomplete")
		}
		return doc{"path": bin, "file": item}, nil
	}
	info, id, digest, e := stream(bin, nil)
	if e != nil || id.Links != 1 {
		return nil, errors.New("Claude image unavailable")
	}
	return doc{"path": bin, "sha256": digest, "size": info.Size(), "device": id.Device, "ino": json.Number(id.File)}, nil
}

func claudeLayout(root string) ([]doc, error) {
	var dirs []doc
	for _, name := range append([]string{""}, claudeDomains...) {
		path := filepath.Join(root, name)
		_, ok, e := observe(path, "dir")
		if e != nil {
			return nil, e
		}
		if !ok && name != "" {
			continue
		}
		id, e := directoryIdentity(path)
		if e != nil {
			return nil, e
		}
		dirs = append(dirs, doc{"path": path, "identity": []any{id["device"], id["file_id"]}})
	}
	return dirs, nil
}

// A record covers every transcript copy for this UUID within one physical
// config directory. Directory-only orphans in a different project cannot be
// silently included or left behind. parentUuid identifies a message.
func claudeSnapshot(root, id string, after bool) (doc, error) {
	dirs, e := claudeLayout(root)
	if e != nil {
		return nil, e
	}
	rows, fail := claudeInventory(options{"claude_config_dir": {root}}, "", true)
	if len(fail) > 0 {
		return nil, errors.New(stringAt(fail[0], "message"))
	}
	keep := []doc{}
	var selected doc
	projects := map[string]bool{}
	for _, row := range rows {
		a, e := actionFor("claude", row)
		if e != nil {
			return nil, e
		}
		if row["session_id"] != id {
			keep = append(keep, doc{"session_id": row["session_id"], "manifest": a.approval["manifest"]})
			continue
		}
		if after || selected != nil {
			return nil, errors.New("Claude target still present or ambiguous")
		}
		for _, project := range stringValues(row["project_paths"]) {
			projects[norm(project)] = true
		}
		actions, e := frozenBindings(nativeScope{engine: "claude", root: root, owner: root}, nativePlan{engine: "claude", actions: []nativeAction{a}})
		if e != nil {
			return nil, e
		}
		selected = actions[0]
	}
	if !after && selected == nil {
		return nil, errors.New("Claude transcript unavailable in bound config directory")
	}
	for _, dir := range dirs[1:] {
		path := stringAt(dir, "path")
		domain := filepath.Base(path)
		names, e := children(path)
		if e != nil {
			return nil, e
		}
		for _, p := range names {
			if domain == "projects" {
				if _, present, err := observe(filepath.Join(p, id), "dir"); err != nil || present && !projects[norm(p)] {
					return nil, errors.New("unowned Claude project sidecar")
				}
			} else {
				name := filepath.Base(p)
				match, _ := auxName(domain, strings.ToLower(name), id)
				exact, _ := auxName(domain, name, id)
				if match && (after || !exact) {
					return nil, errors.New("Claude auxiliary record remains or has ambiguous spelling")
				}
			}
		}
	}
	return doc{"retained": keep, "approved_directory_metadata": dirs, "selected": selected}, nil
}

func ClaudeJointPlan(o options, f doc, id, path, digest string) (doc, error) {
	root := stringAt(f, "native_root")
	ids := stringValues(f["native_ids"])
	if len(ids) != 1 || !uuidPattern.MatchString(ids[0]) || strings.ToLower(ids[0]) != ids[0] || hostfs.Local(root) == "" {
		return nil, errors.New("select one complete Claude UUID in one bound root")
	}
	real, e := legacy.PhysicalPath(root)
	if e != nil || real != root {
		return nil, errors.New("unresolved Claude configuration directory")
	}
	runtime, e := claudeRuntime(o, f)
	if e != nil {
		return nil, e
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return nil, e
	}
	guards, e := FreezeOtherFrontendRoots(nil, home, arg(o, "client"), stringAt(f, "profile"))
	if e != nil {
		return nil, e
	}
	snapshot, e := claudeSnapshot(root, ids[0], false)
	if e != nil {
		return nil, e
	}
	if arg(o, "client") == "orca" {
		payload := asObject(asObject(asObject(snapshot["selected"])["impact"])["external_action_payload"])
		if e = orcaClaudeCursor(f, payload); e != nil {
			return nil, e
		}
	}
	child := doc{"schema_version": "ratel.claude-joint.v1", "operation_id": id + "-1", "parent_path": path, "frontend_sha256": digest,
		"native_root": root, "native_ids": ids, "engine": "claude", "runtime": runtime, "protection_roots": guards,
		"actions": []doc{asObject(snapshot["selected"])}, "retained": snapshot["retained"], "approved_directory_metadata": snapshot["approved_directory_metadata"]}
	child["plan_sha256"], e = legacy.PlanHash(child)
	if e != nil {
		return nil, e
	}
	return child, ClaudeJointValidate(child, f, o, id, path, digest)
}

func ClaudeJointValidate(c, f doc, o options, id, path, digest string) error {
	h, e := legacy.PlanHash(c)
	root := stringAt(c, "native_root")
	ids := stringValues(c["native_ids"])
	actions := objectValues(c["actions"])
	bin := stringAt(asObject(c["runtime"]), "path")
	if e != nil || c["plan_sha256"] != h || c["schema_version"] != "ratel.claude-joint.v1" || c["operation_id"] != id+"-1" || c["parent_path"] != path ||
		c["frontend_sha256"] != digest || len(digest) != 64 || c["engine"] != "claude" || f["engine"] != "claude" || !slices.Equal(o["engine"], []string{"claude"}) ||
		hostfs.Local(root) == "" || root != f["native_root"] || len(ids) != 1 || !uuidPattern.MatchString(ids[0]) || !slices.Equal(ids, stringValues(f["native_ids"])) ||
		len(actions) != 1 || actions[0]["kind"] != "delete_claude_session" || actions[0]["thread_id"] != ids[0] || len(stringValues(c["protection_roots"])) == 0 ||
		hostfs.Local(bin) == "" || f["claude_bin"] != nil && f["claude_bin"] != bin || len(o["claude_bin"]) > 0 && norm(arg(o, "claude_bin")) != norm(bin) ||
		len(o["claude_config_dir"]) > 0 && norm(arg(o, "claude_config_dir")) != norm(root) {
		return errors.New("Claude joint selection or approval mismatch")
	}
	a := asObject(asObject(actions[0]["impact"])["external_action_payload"])
	aid := "claude-session:v1:" + hashJSON(doc{"config_dir": norm(root), "session_id": ids[0]})
	if a["session_id"] != ids[0] || a["config_dir"] != norm(root) || actions[0]["action_id"] != aid || a["action_id"] != aid {
		return errors.New("invalid Claude action binding")
	}
	_, e = plainNodes(nativeScope{engine: "claude", root: root}, nativeAction{approval: a})
	return e
}

func checkClaude(parent doc, after bool) error {
	c := asObject(parent["native_plan"])
	home, e := os.UserHomeDir()
	if e != nil {
		return e
	}
	client := stringValues(asObject(parent["selection"])["client"])
	if len(client) != 1 {
		return errors.New("missing frontend owner")
	}
	guards, e := FreezeOtherFrontendRoots(nil, home, client[0], stringAt(asObject(parent["frontend"]), "profile"))
	if e != nil || !slices.Equal(guards, stringValues(c["protection_roots"])) {
		return errors.New("independent Claude reference sources changed")
	}
	now, e := claudeSnapshot(stringAt(c, "native_root"), stringValues(c["native_ids"])[0], after)
	if e != nil {
		return e
	}
	for _, key := range []string{"retained", "approved_directory_metadata"} {
		if hashJSON(now[key]) != hashJSON(c[key]) {
			return fmt.Errorf("Claude %s changed", key)
		}
	}
	if !after && hashJSON(now["selected"]) != hashJSON(objectValues(c["actions"])[0]) {
		return errors.New("Claude approved manifest changed")
	}
	return nil
}
