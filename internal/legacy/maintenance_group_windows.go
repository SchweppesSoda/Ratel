package legacy

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// ExecuteMaintenanceGroup publishes a frozen maintenance group and its observed
// checkpoint together. The ordinary journal remains readable by both clients.
func ExecuteMaintenanceGroup(root string, plan doc, queue *hostfs.FileTransaction, execute func(Checkpoint) (BatchResult, error)) (doc, error) {
	scope := obj(plan["scope"])
	categories := list(scope["categories"])
	bundle := scope["client"] == "cindy" && len(categories) == 1 && categories[0] == "skill-bundles" &&
		obj(obj(obj(plan["artifact_evidence"])["bundle_evidence"])["go_namespace"]) != nil
	if queue == nil || plan["writer"] != "client-artifact-maintenance" || (!bundle && scope["client"] != "workbuddy") ||
		plan["mutation_family"] != "cleanup_client_artifacts" || len(list(scope["approved_directory_metadata"])) == 0 {
		return nil, errors.New("invalid maintenance transaction scope")
	}
	var directories []any
	if bundle {
		directories = list(scope["approved_directory_metadata"])
	}
	return executeFileGroup(root, plan, queue, directories, execute)
}

// ExecuteIndexGroup commits an aggregate repair and its observation together.
// Only new approvals with the native home and rollout leases use this path.
func ExecuteIndexGroup(root string, plan doc, tx *hostfs.FileTransaction, execute func(Checkpoint) (BatchResult, error)) (doc, error) {
	auth := obj(plan["authorization"])
	actions := list(auth["root_actions"])
	dirs := list(plan["approved_directory_metadata"])
	if tx == nil || plan["schema_version"] != "larj.agent-plan.v1" || auth["mutation_kind"] != "repair_legacy_index" ||
		len(actions) != 1 || obj(actions[0])["kind"] != "repair_legacy_index" || obj(plan["native_legacy_repair"]) == nil ||
		len(dirs) < 2 || len(dirs) > 3 || obj(dirs[0])["path"] != root {
		return nil, errors.New("invalid aggregate index transaction scope")
	}
	return executeFileGroup(root, plan, tx, dirs, execute)
}

// ExecuteOfflineGroup joins the two offline receipts and the observed event
// to the same transaction. The original child hash binds the parent approval.
func ExecuteOfflineGroup(root string, plan doc, tx *hostfs.FileTransaction, dirs []any, execute func(Checkpoint) (BatchResult, error)) (doc, error) {
	outer, inner := root, ""
	expected := 2
	switch plan["writer"] {
	case "orca_joint_database":
		if plan["mutation_family"] == "delete_orca_frontend" {
			inner = filepath.Join(root, "profiles")
			if len(dirs) == 2 && obj(dirs[1])["path"] == root && filepath.Dir(root) != root {
				outer, inner = filepath.Dir(root), root
			}
		}
	case "t3code_offline_database":
		inner = filepath.Join(root, "userdata")
		if actions, ok := plan["actions"].([]doc); ok && len(actions) == 1 && obj(actions[0]["web_cache"]) != nil {
			cache := obj(actions[0]["web_cache"])
			dir := filepath.Dir(text(cache["database"]))
			if plan["mutation_family"] != "delete_t3code_frontend" || actions[0]["kind"] != "delete_t3code_frontend" ||
				cache["object_store"] != "thread" || !local(text(cache["database"])) || filepath.Base(filepath.Dir(dir)) != "IndexedDB" ||
				len(dirs) != 3 || obj(dirs[2])["path"] != dir {
				return nil, errors.New("invalid T3 cache transaction scope")
			}
			expected = 3
		}
	case "paseo_offline_registry":
		inner = filepath.Join(root, "agents")
	case "herdr_joint_profile":
		if plan["mutation_family"] == "delete_herdr_frontend" && filepath.Dir(root) != root {
			outer, inner = filepath.Dir(root), root
		}
	case "cindy_joint_database":
		// Cindy's account databases sit directly in the profile. A lease on
		// its membership can advance the parent clock even on rollback.
		if plan["mutation_family"] == "delete_frontend_session" && filepath.Dir(root) != root {
			outer, inner = filepath.Dir(root), root
		}
		if len(dirs) == 3 && validCindyLocationDir(root, list(plan["actions"]), obj(dirs[2])) {
			expected = 3
		}
		if plan["mutation_family"] == "delete_cindy_locations" && filepath.Dir(root) != root && len(dirs) == 3 && hashOK(plan, "plan_sha256") {
			actions := list(plan["actions"])
			if len(actions) == 1 && validOrphanLocations(root, obj(actions[0]), obj(dirs[2])) {
				outer, inner, expected = filepath.Dir(root), root, 3
			}
		}
	}
	if tx == nil || inner == "" || plan["schema_version"] != "larj.child-operation-plan.v1" ||
		obj(plan["target"])["codex_home"] != root || len(dirs) != expected ||
		obj(dirs[0])["path"] != outer || obj(dirs[1])["path"] != inner {
		return nil, errors.New("invalid offline transaction scope")
	}
	if clocks, ok := plan["independent_lease_clocks"]; ok {
		if plan["writer"] != "cindy_joint_database" || len(list(clocks)) == 0 || !hashOK(plan, "plan_sha256") {
			return nil, errors.New("invalid independent lease clocks")
		}
		dirs = append(dirs[:len(dirs):len(dirs)], list(clocks)...)
	}
	return executeFileGroup(root, plan, tx, dirs, execute)
}

func validOrphanLocations(root string, action, extra doc) bool {
	db := text(action["database"])
	owner := CindyOwnerDigest(db)
	dir := filepath.Join(root, "codex-accounts", owner, "thread-index", "locations")
	paths := list(action["remove_thread_locations"])
	if owner == "" || filepath.Dir(db) != root || action["kind"] != "delete_cindy_locations" || action["thread_location_directory"] != dir ||
		extra["path"] != dir || extra["reason"] != "selected Cindy thread location membership" || len(paths) == 0 {
		return false
	}
	for _, raw := range paths {
		if filepath.Dir(text(raw)) != dir || filepath.Ext(text(raw)) != ".json" {
			return false
		}
	}
	return true
}

// The indexed thread's owner comes from the exact database action. Creating
// a guard for an absent ancestor can touch its closest existing parent.
func validCindyLocationDir(root string, actions []any, extra doc) bool {
	if len(actions) != 2 {
		return false
	}
	session, reference := obj(actions[0]), obj(actions[1])
	db := text(session["database"])
	owner := CindyOwnerDigest(db)
	dir := text(extra["path"])
	if session["kind"] != "delete_frontend_session" || reference["kind"] != "remove_frontend_reference" ||
		owner == "" || filepath.Dir(db) != root ||
		reference["thread_location_directory"] != dir || extra["reason"] != "selected Cindy thread location membership" {
		return false
	}
	accounts := filepath.Join(root, "codex-accounts")
	for path := filepath.Join(accounts, owner, "thread-index", "locations"); path != root; path = filepath.Dir(path) {
		if path == dir {
			return true
		}
	}
	return false
}

func executeFileGroup(root string, plan doc, queue *hostfs.FileTransaction, directories []any, execute func(Checkpoint) (BatchResult, error)) (doc, error) {
	return executeFileGroupMember(root, plan, queue, directories, true, execute)
}

// A joined writer stages secondary observations first. Only the coordinator
// commits the shared transaction, with its own observation as the last member.
func executeFileGroupMember(root string, plan doc, queue *hostfs.FileTransaction, directories []any, publish bool, execute func(Checkpoint) (BatchResult, error)) (doc, error) {
	if execute == nil {
		return nil, errors.New("missing file group executor")
	}
	var times doc
	persist := func(j *journal, stage string, attrs doc) error {
		if len(directories) != 0 && stage == "mutation_started" {
			// NTFS can update a parent clock even on rollback. Preserve the
			// pre-lease observation for a cold reader of an interrupted batch.
			times = doc{}
			for _, item := range directories {
				path := text(obj(item)["path"])
				clock, ok := approvedDirectoryClock(obj(item))
				if !ok {
					return errors.New("approved directory unavailable or replaced")
				}
				times[path] = clock
			}
			attrs["directory_write_times_ns"] = times
		}
		tx := queue
		if stage != "mutation_observed" {
			var err error
			tx, err = hostfs.StartFileTransaction()
			if err != nil {
				return err
			}
			defer tx.Close()
		}
		release, err := hostfs.FenceDirectory(j.dir)
		if err != nil {
			return err
		}
		defer release()
		event := j.checkpointEvent(stage, attrs)
		line, err := canonical(event)
		if err != nil {
			return err
		}
		j.recordCheckpoint(event)
		state, err := canonical(j.state)
		if err != nil {
			return err
		}
		line, state = append(line, '\n'), append(state, '\n')
		if err = j.stageCheckpointFile(tx, "events.jsonl", line, true); err != nil {
			return err
		}
		if err = j.stageCheckpointFile(tx, "state.json", state, false); err != nil {
			return err
		}
		if stage != "mutation_observed" || publish {
			if err = tx.Commit(); err != nil {
				return err
			}
		}
		j.raw["events.jsonl"] = append(j.raw["events.jsonl"], line...)
		j.raw["state.json"] = state
		return nil
	}
	return executeBatch(root, plan, func(mark Checkpoint) (BatchResult, error) {
		r, err := execute(mark)
		// The first rename can succeed even if moving back fails.
		if !r.Modified && times != nil {
			r.Modified = directoryClockDrift(times, directories)
		}
		return r, err
	}, persist)
}

func (j *journal) stageCheckpointFile(tx *hostfs.FileTransaction, name string, data []byte, appendOnly bool) error {
	path := filepath.Join(j.dir, name)
	// Stat by handle before opening the exclusive transacted handle.
	// Windows Lstat may defer the file ID lookup until SameFile.
	original, err := checkedFile(path, os.O_RDONLY)
	if err != nil {
		return err
	}
	before, err := original.Stat()
	original.Close()
	if err != nil {
		return err
	}
	f, err := tx.OpenJournal(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || reparse(st) || !os.SameFile(before, st) {
		return errors.New("checkpoint file changed")
	}
	one, err := singleLink(f)
	if err != nil || !one {
		return errors.New("checkpoint link count changed")
	}
	expected := j.raw[name]
	current, err := io.ReadAll(io.LimitReader(f, int64(len(expected))+1))
	if err != nil || len(expected) == 0 || !bytes.Equal(current, expected) {
		return errors.New("checkpoint contents changed")
	}
	if !appendOnly {
		if _, err = f.Seek(0, io.SeekStart); err != nil {
			return err
		}
	}
	if _, err = f.Write(data); err != nil {
		return err
	}
	if !appendOnly {
		if err = f.Truncate(int64(len(data))); err != nil {
			return err
		}
	}
	if err = f.Sync(); err != nil {
		return err
	}
	return f.Close()
}
