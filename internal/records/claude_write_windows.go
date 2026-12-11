package records

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
	"golang.org/x/sys/windows"
)

func claudeLease(tx *hostfs.FileTransaction, c doc) (func(), error) {
	root := stringAt(c, "native_root")
	release, e := hostfs.FenceDirectory(root)
	if e != nil {
		return nil, e
	}
	held := []*os.File{}
	closeAll := func() {
		for _, f := range held {
			f.Close()
		}
		release()
	}
	fail := func(err error) (func(), error) { closeAll(); return nil, err }
	// Paseo and T3 already hold the binary whose digest is in their objects.
	// Other frontends delegate that lease to this writer.
	runtime := asObject(c["runtime"])
	if runtime["file"] == nil {
		binary := stringAt(runtime, "path")
		releaseBin, err := hostfs.FenceDirectory(filepath.Dir(binary))
		if err != nil {
			return fail(err)
		}
		releaseRoot := release
		release = func() { releaseBin(); releaseRoot() }
		ptr, err := windows.UTF16PtrFromString(binary)
		if err != nil {
			return fail(err)
		}
		h, err := windows.CreateFile(ptr, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
		if err != nil {
			return fail(err)
		}
		f := os.NewFile(uintptr(h), binary)
		held = append(held, f)
		id, ok := hostfs.OpenIdentity(f)
		digest := sha256.New()
		size, err := io.Copy(digest, f)
		got := doc{"path": binary, "device": id.Device, "ino": json.Number(id.File), "sha256": hex.EncodeToString(digest.Sum(nil)), "size": size}
		if err != nil || !ok || id.Links != 1 || hostfs.CheckStreams(f, false) != nil || hashJSON(got) != hashJSON(runtime) {
			return fail(errors.New("Claude binary changed"))
		}
	}
	for _, domain := range claudeDomains {
		path := filepath.Join(root, domain)
		_, present, err := observe(path, "dir")
		if err != nil {
			return fail(err)
		}
		if present {
			err = tx.FreezeNames(path)
		} else {
			err = tx.ReserveDirectory(path)
		}
		if err != nil {
			return fail(fmt.Errorf("Claude domain lease %s: %w", domain, err))
		}
	}
	// Directory leases protect membership. Pinned readers also exclude in-place
	// edits of retained transcripts, subagent output and auxiliary files.
	for _, row := range objectValues(c["retained"]) {
		for _, item := range objectValues(row["manifest"]) {
			if item["node_type"] != "file" {
				continue
			}
			path := stringAt(item, "path")
			ptr, err := windows.UTF16PtrFromString(path)
			if err != nil {
				return fail(err)
			}
			h, err := windows.CreateFile(ptr, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
			if err != nil {
				return fail(err)
			}
			f := os.NewFile(uintptr(h), path)
			held = append(held, f)
			if hostfs.CheckStreams(f, false) != nil {
				return fail(errors.New("Claude retained file has alternate streams"))
			}
		}
	}
	return closeAll, nil
}

func ClaudeJointHold(parent doc) (func(), error) {
	tx, e := hostfs.StartFileTransaction()
	if e != nil {
		return nil, e
	}
	closeAll, e := claudeLease(tx, asObject(parent["native_plan"]))
	if e != nil {
		tx.Close()
		return nil, e
	}
	release := func() { closeAll(); tx.Close() }
	if e = checkClaude(parent, true); e != nil {
		release()
		return nil, e
	}
	return release, nil
}

func stageClaudeNode(tx *hostfs.FileTransaction, n nativeNode) error {
	var f *os.File
	var e error
	if n.directory {
		f, e = tx.OpenDirectory(n.path)
	} else {
		f, e = tx.Open(n.path, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.OPEN_EXISTING, nil)
	}
	if e != nil {
		return e
	}
	defer f.Close()
	id, ok := hostfs.OpenIdentity(f)
	if !ok || hashJSON([]any{id.Device, json.Number(id.File)}) != hashJSON([]any{n.stat["dev"], n.stat["ino"]}) || hostfs.CheckStreams(f, n.directory) != nil {
		return errors.New("Claude manifest member changed physical identity")
	}
	if !n.directory {
		h := sha256.New()
		if _, e = io.Copy(h, f); e != nil || id.Links != 1 || hex.EncodeToString(h.Sum(nil)) != n.digest {
			return errors.New("Claude manifest file changed or acquired an alias")
		}
	}
	if e = f.Close(); e != nil {
		return e
	}
	if n.directory {
		return tx.RemoveDirectory(n.path)
	}
	return tx.Remove(n.path)
}

func writeClaude(parent doc, tx *hostfs.FileTransaction, mark legacy.Checkpoint) (legacy.BatchResult, error) {
	r := legacy.BatchResult{Goal: "blocked"}
	c := asObject(parent["native_plan"])
	action := objectValues(c["actions"])[0]
	aid := stringAt(action, "action_id")
	payload := asObject(asObject(action["impact"])["external_action_payload"])
	nodes, e := plainNodes(nativeScope{engine: "claude", root: stringAt(c, "native_root")}, nativeAction{approval: payload})
	if e != nil {
		return r, e
	}
	orderNodes(nodes)
	if e = checkClaude(parent, false); e != nil {
		return r, e
	}
	if e = mark(aid, "mutation_started", false); e != nil {
		return r, e
	}
	release, e := claudeLease(tx, c)
	if e != nil {
		return r, e
	}
	defer release()
	if e = checkClaude(parent, false); e != nil {
		return r, e
	}
	for _, n := range nodes {
		if e = stageClaudeNode(tx, n); e != nil {
			return r, fmt.Errorf("stage Claude manifest member %s: %w", n.path, e)
		}
	}
	if e = mark(aid, "mutation_observed", true); e != nil {
		return r, e
	}
	r.Modified = true
	if e = checkClaude(parent, true); e != nil {
		return r, e
	}
	if e = mark(aid, "verified", false); e != nil {
		return r, e
	}
	r.Goal, r.ScanComplete, r.Verified = "complete", true, []string{aid}
	return r, nil
}

func ClaudeJointStep(verb string, parent doc, _ []string) (doc, error) {
	c := asObject(parent["native_plan"])
	root, cid := stringAt(c, "native_root"), stringAt(c, "operation_id")
	fact := doc{"goal_status": "unknown", "modified": false, "mutation_started": false, "blockers": []doc{}}
	batches := objectValues(parent["child_batches"])
	if len(batches) != 2 || cid != stringAt(parent, "operation_id")+"-1" || batches[0]["child_operation_id"] != cid || batches[0]["location"] != root {
		return fact, errors.New("Claude child does not belong to this parent")
	}
	child, e := legacy.ChildDocument(parent, batches[0])
	if e != nil {
		return fact, e
	}
	child["writer"], child["parent_sha256"], child["approved_directory_metadata"] = "claude_joint_manifest", parent["plan_sha256"], c["approved_directory_metadata"]
	h, e := legacy.PlanHash(child)
	if e != nil {
		return fact, e
	}
	child["plan_sha256"] = h
	uncertain := func(err error) (doc, error) {
		m, s, _ := legacy.InterruptedFacts(root, cid, h)
		m2, s2 := legacy.ContendedBatchFacts(root, cid, h)
		fact["modified"] = fact["modified"] == true || m || m2
		fact["mutation_started"] = fact["mutation_started"] == true || s || s2
		fact["goal_status"] = "unknown"
		return fact, err
	}
	j, e := legacy.LookupBatch(root, cid)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return uncertain(e)
	}
	if e == nil {
		owner := j.Plan
		if owner == nil {
			owner = j.Receipt
		}
		if owner["plan_sha256"] != h {
			return uncertain(errors.New("Claude child belongs to another approval"))
		}
		aid := stringAt(objectValues(c["actions"])[0], "action_id")
		_, m, s := stateEvidence(j)
		fact["modified"], fact["mutation_started"] = m || j.Locked && j.DirectoryClockChanged(aid, c["approved_directory_metadata"]), s
		if j.MutationObserved(aid) || j.Receipt["goal_status"] == "complete" && m && s {
			if e = checkClaude(parent, true); e != nil {
				fact["previously_completed"] = m && s
				return fact, e
			}
			fact["goal_status"] = "complete"
			return fact, nil
		}
		if j.Locked || m || s || j.Receipt != nil {
			return fact, errors.New("Claude dispatch lacks an original commit observation")
		}
	}
	if e = checkClaude(parent, false); e != nil {
		fact["goal_status"] = "blocked"
		fact["blockers"] = []doc{{"blocker_code": "claude_approved_scope_changed", "scope": "child:" + cid, "message": e.Error()}}
		return fact, nil
	}
	fact["goal_status"] = "ready"
	if verb != "apply" {
		return fact, nil
	}
	tx, e := hostfs.StartFileTransaction()
	if e != nil {
		return fact, e
	}
	defer tx.Close()
	result, e := legacy.ExecuteClaudeGroup(root, child, tx, func(mark legacy.Checkpoint) (legacy.BatchResult, error) { return writeClaude(parent, tx, mark) })
	if e != nil {
		return uncertain(e)
	}
	if result["goal_status"] != "complete" {
		return result, errors.New("Claude transaction did not complete")
	}
	return result, nil
}
