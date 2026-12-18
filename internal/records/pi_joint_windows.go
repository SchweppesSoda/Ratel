package records

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// Every JSONL participates in the approval, including unselected children.
// parentSession links are retained and never expand the deletion scope.
func piJointScan(agent, root, profile string, targets map[string]string, after bool) (nativePlan, doc, error) {
	p := nativePlan{engine: "pi"}
	dirs, keep := doc{}, doc{}
	bad := errors.New("Pi session owner, header, path or membership is unqualified")
	for _, path := range []string{agent, root} {
		if hostfs.Local(path) == "" || canonical(path) != path {
			return p, nil, bad
		}
		id, err := directoryIdentity(path)
		if err != nil {
			return p, nil, err
		}
		dirs[path] = id
	}
	entries, err := children(root)
	if err != nil {
		return p, nil, err
	}
	for _, path := range entries {
		info, ok, e := observe(path, "")
		if e != nil || !ok {
			return p, nil, bad
		}
		if info.IsDir() {
			id, e := directoryIdentity(path)
			if e != nil {
				return p, nil, e
			}
			dirs[path] = id
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return p, nil, err
	}
	rows, fail := piProfileCatalog(options{"pi_agent_dir": {agent}, "pi_session_dir": {root}}, home, profile)
	if len(fail) > 0 || len(targets) == 0 {
		return p, nil, bad
	}
	seen := map[string]bool{}
	for _, r := range rows {
		id, path := stringAt(r, "session_id"), stringAt(r, "_file")
		key := strings.ToLower(id)
		if seen[key] || !uuidPattern.MatchString(id) || stringAt(r, "cwd") == "" {
			return p, nil, bad
		}
		seen[key] = true
		want, selected := targets[id]
		if !selected {
			keep[path] = doc{"id": id, "file": r["file"]}
			continue
		}
		if after || want != path {
			return p, nil, bad
		}
		a, e := actionFor("pi", r)
		if e != nil {
			return p, nil, e
		}
		p.actions = append(p.actions, a)
	}
	if !after && len(p.actions) != len(targets) {
		return p, nil, bad
	}
	for _, path := range targets {
		if after {
			if _, ok, e := observe(path, ""); e != nil || ok {
				return p, nil, bad
			}
		}
	}
	slices.SortFunc(p.actions, func(a, b nativeAction) int {
		return strings.Compare(stringAt(a.approval, "action_id"), stringAt(b.approval, "action_id"))
	})
	payloads := []doc{}
	for _, a := range p.actions {
		payloads = append(payloads, a.approval)
	}
	p.fingerprint = "sha256:" + hashJSON(doc{"schema_version": 1, "actions": payloads})
	return p, doc{"directories": dirs, "retained": keep}, nil
}

func piJointFence(proof doc) (func(), error) {
	var releases []func()
	release := func() {
		for _, close := range releases {
			close()
		}
	}
	for path, want := range asObject(proof["directories"]) {
		close, e := hostfs.FenceDirectory(filepath.Clean(path))
		if e != nil {
			release()
			return nil, e
		}
		releases = append(releases, close)
		got, e := directoryIdentity(path)
		if e != nil || hashJSON(got) != hashJSON(want) {
			release()
			return nil, errors.New("Pi directory replaced")
		}
	}
	return release, nil
}
