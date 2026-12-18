package native

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/paseo"
)

// Only the generated nine-byte base64url form. Environment overrides
// may contain arbitrary text and confer no profile ownership.
var paseoServerID = regexp.MustCompile("^srv_[A-Za-z0-9_-]{12}\\n$")

func (p *referenceProbe) paseo(root string) error {
	rows, issues := paseo.InventorySnapshot(root)
	var err error
	p.counts["agents"] = len(rows)
	for _, issue := range issues {
		err = unproven
		p.counts["registry_unverified"]++
		switch issue.Code {
		case "paseo_registry_unreadable", "paseo_registry_identity_unverified", "paseo_snapshot_changed", "paseo_nested_registry_not_covered", "paseo_path_redirected_or_special":
			p.counts[issue.Code]++
		default:
			p.counts["unverified_agent_files"]++
		}
	}
	for _, r := range rows {
		for _, ref := range r.References {
			p.match("agent_registry", ref.Value)
		}
		if r.Unknown || r.OpaqueSession || r.OpaqueNative && !r.Projected {
			err = unproven
		}
	}
	if e := p.paseoDaemon(root); e != nil {
		p.counts["daemon_unverified"]++
		err = e
	}
	if e := p.creations(filepath.Join(root, "creations")); e != nil {
		p.counts["creations_unverified"]++
		err = e
	}
	// These names can restore agents. Count entries without inspecting
	// timelines or request contents, which can contain conversation text.
	for _, area := range []string{"agent-timelines", "schedules", "agent-requests"} {
		path := filepath.Join(root, area)
		if _, e := observed(path, "dir"); errors.Is(e, os.ErrNotExist) {
			continue
		}
		entries, e := names(path, 4096)
		if e != nil {
			return e
		}
		p.counts[strings.ReplaceAll(area, "-", "_")+"_entries"] = len(entries)
	}
	return err
}

// The daemon persists timelines and pending delivery separately from agent
// registrations. Only count payload tables. Never project row or text_json.
func (p *referenceProbe) paseoDaemon(root string) error {
	path := filepath.Join(root, "paseo.db")
	if _, err := observed(path, "file"); errors.Is(err, os.ErrNotExist) {
		p.counts["daemon_database_absent"]++
		for _, suffix := range []string{"-shm", "-wal", "-journal"} {
			if _, e := observed(path+suffix, "file"); !errors.Is(e, os.ErrNotExist) {
				return unproven
			}
		}
		return nil
	}
	p.counts["daemon_database_present"]++
	return p.inspectSQLite(root, path, func(ctx context.Context, tx *sql.Tx) error {
		if ok, err := plainTable(ctx, tx, "schema_versions"); err != nil || !ok {
			return unproven
		}
		var modules, known int
		if err := tx.QueryRowContext(ctx, `SELECT count(*),count(*) FILTER (WHERE
			(module COLLATE BINARY='timeline' AND version=2 AND min_reader_version=2)
			OR (module COLLATE BINARY='agent_message_queues' AND version=1 AND min_reader_version=1))
			FROM schema_versions HAVING count(DISTINCT module COLLATE BINARY)=2`).Scan(&modules, &known); err != nil || modules != 2 || known != 2 {
			return unproven
		}
		p.counts["daemon_modules"] = modules
		for _, table := range []string{"timeline_scopes", "timeline_rows", "timeline_text", "timeline_source_ranges", "timeline_retirements", "timeline_retired_keys", "agent_message_queue_recipients", "agent_message_queue_items"} {
			ok, err := plainTable(ctx, tx, table)
			if err != nil || !ok {
				return unproven
			}
			var count int
			if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil {
				return err
			}
			p.counts[table] = count
		}
		for _, q := range []referenceQuery{
			{"timeline_scopes", "timeline_switch_handles", structuredReferences("timeline_scopes", "provider_switch", "")},
			{"agent_message_queue_items", "queue_switch_handles", structuredReferences("agent_message_queue_items", "provider_switch_json", "")},
		} {
			if err := p.project(ctx, tx, q, q.count); err != nil {
				return err
			}
		}
		return nil
	})
}

// A claim is named for the created object and contains the receipt digest.
// Checking both directions catches orphaned claims and unfinished creations.
func (p *referenceProbe) creations(dir string) error {
	if _, err := observed(dir, "dir"); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	paths, err := names(dir, 4096)
	if err != nil {
		return err
	}
	before, e := profileMembers(dir, paths)
	if e != nil {
		return e
	}
	if err := scanCreations(paths, p, nil); err != nil {
		return err
	}
	after, err := names(dir, 4096)
	if err != nil || !same(paths, after) {
		return changed
	}
	current, e := profileMembers(dir, after)
	if e != nil || !same(current, before) {
		return changed
	}
	return nil
}

func creationName(file string) (string, string, bool) {
	name, ext, ok := strings.Cut(file, ".")
	return name, ext, ok && digestName.MatchString(name) && (ext == "claim" || ext == "json")
}

// Inspection can project agent handles. A writer instead requires an entire
// set of completed workspace-only receipts and pins the same bytes it parsed.
func scanCreations(paths []string, p *referenceProbe, files doc) error {
	if (p == nil) == (files == nil) {
		return unproven
	}
	completed := 0
	receipts, claims := map[string]string{}, map[string]string{}
	remaining := int64(64 << 20)
	for _, path := range paths {
		name, ext, ok := creationName(filepath.Base(path))
		if !ok {
			return unproven
		}
		limit := int64(4 << 20)
		if files != nil {
			limit = 1 << 20
		}
		if ext == "claim" {
			limit = 64
		}
		proof, b, err := fileImage(path, min(remaining, limit))
		if err != nil {
			return err
		}
		remaining -= int64(len(b))
		if files != nil {
			files[path] = proof
		} else if p.inspected != nil {
			p.inspected.track("creations", path, hash(proof))
		}
		if ext == "claim" {
			if !digestName.MatchString(string(b)) {
				return unproven
			}
			claims[name] = string(b)
			continue
		}
		raw, e := hostfs.DecodeJSON(b)
		entry, ok := raw.(doc)
		if e != nil || !ok || files != nil && !workspaceOnly(entry) {
			return unproven
		}
		s, _ := entry["snapshot"].(doc)
		kind, key := str(s["kind"]), str(s["idempotencyKey"])
		if (kind != "agent" && kind != "workspace") || key == "" || name != hash([]string{kind, key}) {
			return unproven
		}
		if p != nil {
			p.counts[kind+"_receipts"]++
			if err := p.agentCreation(s); err != nil {
				return err
			}
		}
		id := str(s[kind+"Id"])
		// A single createWorkspace can also provision an agent. Both
		// resource claims must point to that same receipt.
		if kind == "workspace" && s["agentId"] != nil {
			agentClaim := hash([]string{"agent", str(s["agentId"])})
			if receipts[agentClaim] != "" {
				return unproven
			}
			receipts[agentClaim] = name
			p.counts["workspace_agent_claims"]++
		}
		claim := hash([]string{kind, id})
		_, hasFlight := entry["inFlight"]
		if id == "" || receipts[claim] != "" || !hasFlight || entry["inFlight"] != nil || s["phase"] != "completed" || s["error"] != nil || (s["outcomeUnknown"] != nil && s["outcomeUnknown"] != false) {
			return unproven
		}
		receipts[claim] = name
		completed++
	}
	if !same(receipts, claims) {
		return unproven
	}

	if p != nil {
		p.counts["claims"] = len(claims)
		p.counts["creations"] = completed
	}
	return nil
}

func (p *referenceProbe) agentCreation(s doc) error {
	if agent, ok := s["agent"].(doc); ok {
		if str(agent["id"]) == "" || agent["id"] != s["agentId"] {
			return unproven
		}
		for _, key := range []string{"persistence", "runtimeInfo"} {
			if agent[key] == nil {
				continue
			}
			fields, ok := agent[key].(doc)
			if !ok {
				return unproven
			}
			for _, field := range []string{"sessionId", "nativeHandle"} {
				if fields[field] == nil {
					continue
				}
				v, ok := fields[field].(string)
				if !ok {
					return unproven
				}
				p.match("creation_receipt", v)
			}
		}
	} else if s["agent"] != nil || s["agentId"] != nil || s["kind"] == "agent" {
		return unproven
	}

	return nil
}

// Only the closed directory-workspace branch of CreationSnapshotSchema.
// No agent, scripts, extension metadata, pending step or nested payload.
func workspaceOnly(entry doc) bool {
	s, _ := entry["snapshot"].(doc)
	w, _ := s["workspace"].(doc)
	rev, _ := s["revision"].(json.Number)
	n, err := rev.Int64()
	if len(entry) != 3 || !digestName.MatchString(str(entry["fingerprint"])) || s["kind"] != "workspace" || err != nil || n < 1 || s["agentId"] != nil || str(w["id"]) == "" || w["id"] != s["workspaceId"] {
		return false
	}
	for _, key := range []string{"agentId", "error"} {
		if _, ok := s[key]; !ok {
			return false
		}
	}
	if len(s) != 8 || w["projectKind"] != "directory" || w["workspaceKind"] != "directory" || w["status"] != "done" {
		return false
	}
	for _, k := range []string{"projectId", "projectDisplayName", "projectRootPath", "name"} {
		if str(w[k]) == "" {
			return false
		}
	}
	if _, ok := w["activityAt"]; !ok {
		return false
	}
	for k, v := range w {
		switch k {
		case "id", "projectId", "projectDisplayName", "projectRootPath", "name", "projectKind", "workspaceKind", "status":
		case "workspaceDirectory", "createdAt", "updatedAt":
			if str(v) == "" {
				return false
			}
		case "scripts", "labels":
			if a, ok := v.([]any); !ok || len(a) != 0 {
				return false
			}
		case "internal", "background":
			if v != false {
				return false
			}
		case "waitingOn", "heartbeatCount":
			if v != json.Number("0") {
				return false
			}
		default:
			if v != nil || !slices.Contains([]string{"activityAt", "statusEnteredAt", "archivingAt", "title", "branch", "baseBranch", "pinnedAt", "projectCustomName", "projectCustomIconRevision", "setupStatus", "gitRuntime", "githubRuntime", "diffStat", "lastUserMessageAt"}, k) {
				return false
			}
		}
	}
	return true
}
