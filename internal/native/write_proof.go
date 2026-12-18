package native

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/SchweppesSoda/Ratel/internal/records"
)

// These observations never store rollout contents or raw SQLite thread values
// in the journal. The keeper digest covers both logical rows and native files.
type writeProof struct {
	titleIndex      doc
	frontend        frontendApproval
	root, runtime   string
	store, database doc
	protected       []string
	vacant          doc
	selected        []string
	selectedActions map[string]string
	cascades        map[string][]string
	selectedBefore  map[string]string
	leaves          map[string]string
}

func plainID(path string) (doc, error) {
	id, _, e := identity(path)
	if e != nil {
		return nil, e
	}
	return doc{"device": id.Device, "file_id": id.Inode}, nil
}
func preparedSnapshot(root string) *catalog { c := snapshotRows(root, true); c.lineage(); return c }
func frontOptions(o options) options {
	f := options{}
	for k, v := range o {
		if k != "codex_bin" && k != "codex_home" {
			f[k] = v
		}
	}
	return f
}
func digestLeaves(c *catalog, cascade bool) (map[string]string, error) {
	if len(c.failures) > 0 || !c.hasDB {
		return nil, errors.New("native row and rollout inventory is incomplete")
	}
	out := map[string]string{}
	edges := map[string]map[string]string{}
	// A singleton may have an unrelated family among its keepers. Logical
	// lineage alone cannot distinguish a changed status or a removed edge
	// still present in a rollout header. Keep the cascade encoding even
	// after its last physical edge disappears. Edge-free singletons retain
	// their existing digest.
	includeEdges := cascade || len(c.edgeStatus) > 0
	if includeEdges {
		for edge, status := range c.edgeStatus {
			if edges[edge[0]] == nil {
				edges[edge[0]] = map[string]string{}
			}
			edges[edge[0]][edge[1]] = status
		}
	}
	var total int64
	for _, id := range c.ids() {
		rr := []doc{}
		for _, r := range c.rollouts[id] {
			s, e := rolloutState(r)
			if e != nil {
				return nil, e
			}
			h := sha256.New()
			_, e = readFile(str(r["path"]), func(rd io.Reader) error {
				n, e := io.Copy(h, io.LimitReader(rd, maxDBBytes-total+1))
				total += n
				if total > maxDBBytes {
					return errors.New("native rollout proof budget exceeded")
				}
				return e
			})
			if e != nil {
				return nil, e
			}
			rr = append(rr, doc{"state": s, "sha256": hex.EncodeToString(h.Sum(nil))})
		}
		d := doc{"row": c.rows[id], "rollouts": rr, "legacy": keys(c.legacy[id]), "parents": keys(c.parents[id]), "children": keys(c.children[id])}
		if includeEdges {
			d["physical_spawn_edges"] = edges[id]
		}
		out[id] = hash(d)
	}
	return out, nil
}
func makeWriteProof(c *catalog, o options, p manualPlan, front frontendApproval) (writeProof, error) {
	z := writeProof{root: c.root, runtime: val(o, "codex_bin"), selected: p.ids, selectedActions: map[string]string{}, frontend: front}
	var e error
	z.store, e = ownerID(c.root)
	if e != nil {
		return z, e
	}
	z.database, e = plainID(filepath.Join(c.root, "state_5.sqlite"))
	if e != nil {
		return z, e
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return z, e
	}
	if front.client == "native" && front.digest != "" || front.cindyJoint() {
		var ids []string
		for _, root := range p.ids {
			ids = append(ids, root)
			ids = append(ids, c.descendants(root)...)
		}
		z.protected, z.vacant, e = independentProtection(frontOptions(o), home, c.root, front, ids...)
		if e == nil && len(z.vacant) > 0 && front.profile == c.root {
			return z, errors.New("a JSON-only Desktop cannot journal independent directory leases before native dispatch")
		}
	} else {
		z.protected, e = records.FreezeOtherFrontendRoots(frontOptions(o), home, front.client, front.profile)
	}
	if e != nil {
		return z, e
	}
	for _, a := range p.approvals {
		root := str(a["thread_id"])
		z.selectedActions[root] = str(a["action_id"])
		if descendants := c.descendants(root); len(descendants) > 0 {
			if z.cascades == nil {
				z.cascades = map[string][]string{}
			}
			z.cascades[root] = descendants
		}
	}
	z.titleIndex, e = freezeTitleIndex(c, p.ids)
	if e != nil {
		return z, e
	}
	z.leaves, e = digestLeaves(c, len(z.cascades) > 0)
	if e == nil && len(z.cascades) > 0 {
		z.selectedBefore = map[string]string{}
		for _, root := range z.selected {
			for _, member := range z.affected(root) {
				z.selectedBefore[member] = z.leaves[member]
			}
		}
	}
	return z, e
}
func (z writeProof) keepers() string {
	selected := map[string]bool{}
	for root := range z.selectedActions {
		for _, id := range z.affected(root) {
			selected[id] = true
		}
	}
	m := map[string]string{}
	for k, v := range z.leaves {
		if !selected[k] {
			m[k] = v
		}
	}
	return hash(m)
}
func (z writeProof) wire() doc {
	d := doc{"root": z.root, "store_identity": z.store, "database_identity": z.database, "protection_paths": z.protected, "selected": z.selectedActions, "keeper_digest": z.keepers(), "original_leaf_digest": hash(z.leaves)}
	if z.titleIndex != nil {
		d["session_index"] = z.titleIndex
	}
	if len(z.vacant) > 0 {
		field := "vacant_frontend_directories"
		for _, raw := range z.vacant {
			entry, _ := raw.(doc)
			if requiresGuardedListing(entry) {
				field = "guarded_frontend_directories"
				break
			}
		}
		d[field] = z.vacant
	}
	if len(z.cascades) > 0 {
		d["cascade_descendants"] = z.cascades
		d["selected_leaf_digests"] = z.selectedBefore
	}
	return d
}

func (z writeProof) validateSource(o options) error {
	independent := z.frontend.client == "native" && z.frontend.digest != "" || z.frontend.cindyJoint()
	if len(z.vacant) != 0 && !independent {
		return unproven
	}
	root, e := ownerID(z.root)
	if e != nil || canonical(root) != canonical(z.store) {
		return errors.New("native store ownership changed")
	}
	db, e := plainID(filepath.Join(z.root, "state_5.sqlite"))
	if e != nil || canonical(db) != canonical(z.database) {
		return errors.New("native database ownership changed")
	}
	if independent {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		var ids []string
		for _, root := range z.selected {
			ids = append(ids, z.affected(root)...)
		}
		absent, vacant, err := independentProtection(frontOptions(o), home, z.root, z.frontend, ids...)
		if err != nil {
			return err
		}
		if !slices.Equal(absent, z.protected) || canonical(vacant) != canonical(z.vacant) {
			return changed
		}
	} else if len(z.protected) == 0 {
		return unproven
	}
	return protectionFor(&catalog{root: z.root}, o, z.frontend, z.protected)
}

func nativeWriteEligible(c *catalog, p manualPlan) error {
	if c.writeSchemaIssue != "" {
		return errors.New(c.writeSchemaIssue)
	}
	for _, id := range p.ids {
		if len(c.children[id]) != 0 {
			requests, err := c.familyRequests(id, len(p.requests) > 0)
			if err != nil {
				return err
			}
			if len(p.requests) > 0 && !slices.Equal(requests, p.requests) {
				return changed
			}
		} else if len(c.parents[id]) != 0 {
			return errors.New("deleting a child separately needs a qualified retained parent")
		}
		if err := c.exclusiveLocator(id); err != nil {
			return err
		}
		if c.rows[id] == nil && (len(c.rollouts[id]) != 1 || !canonicalRollout(c.root, id, str(c.rollouts[id][0]["path"]))) {
			return errors.New("index-free deletion requires an individually selected canonical rollout")
		}
		if c.legacy[id] != nil && len(c.rollouts[id]) == 0 && !c.missingGuardian(id) {
			return errors.New("titled index-only deletion requires an isolated Guardian with an exclusive missing locator")
		}
		if len(c.rollouts[id]) > 1 || c.legacy[id] != nil && (p.proof == nil || p.proof.titleIndex == nil) {
			return errors.New("duplicate rollouts or a legacy index need a separately qualified native writer")
		}
		for _, a := range p.approvals {
			if str(a["thread_id"]) == id && len(a["integrity_approvals"].([]string)) != 0 {
				return errors.New("index ownership mismatch requires its own approved integrity writer")
			}
		}
	}
	return nil
}
func survivorsEqual(expected map[string]string, now map[string]string, removed map[string]bool) bool {
	n := 0
	for k, v := range expected {
		if removed[k] {
			if _, ok := now[k]; ok {
				return false
			}
			continue
		}
		n++
		if now[k] != v {
			return false
		}
	}
	return len(now) == n
}
func selectedIDs(m map[string]string) []string {
	s := make([]string, 0, len(m))
	for k := range m {
		s = append(s, k)
	}
	sort.Strings(s)
	return s
}
