package native

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

// thread/delete can resolve an index-free rollout by its filename. Its name,
// session header and every other retained locator must agree on the owner.
var rolloutUUID = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

// IsThreadID checks the canonical UUID accepted by the native rollout reader.
func IsThreadID(id string) bool { return rolloutUUID.MatchString(id) }

func canonicalRollout(root, id, path string) bool {
	relative, e := filepath.Rel(root, path)
	if e != nil || !filepath.IsLocal(relative) || !rolloutUUID.MatchString(id) {
		return false
	}
	tree, _, ok := strings.Cut(filepath.ToSlash(relative), "/")
	if !ok || (tree != "sessions" && tree != "archived_sessions") {
		return false
	}
	name := filepath.Base(path)
	stamp, ok := strings.CutPrefix(name, "rollout-")
	if !ok {
		return false
	}
	stamp, ok = strings.CutSuffix(stamp, "-"+id+".jsonl")
	if !ok {
		return false
	}
	_, e = time.Parse("2006-01-02T15-04-05", stamp)
	return e == nil
}

type rolloutClaims struct {
	nameConflicts map[string]bool
	indexed       map[string][]string
	err           error
}

func (c *catalog) collectClaims() *rolloutClaims {
	r := &rolloutClaims{nameConflicts: map[string]bool{}, indexed: map[string][]string{}}
	for id, rolls := range c.rollouts {
		for _, roll := range rolls {
			name := strings.TrimSuffix(strings.ToLower(filepath.Base(str(roll["path"]))), ".jsonl")
			if len(name) >= 36 {
				candidate := name[len(name)-36:]
				if rolloutUUID.MatchString(candidate) && candidate != id {
					r.nameConflicts[candidate] = true
				}
			}
		}
	}
	for owner, row := range c.rows {
		path := str(row["rollout_path"])
		if path == "" {
			continue
		}
		if !filepath.IsAbs(path) && filepath.IsLocal(path) {
			path = filepath.Join(c.root, path)
		}
		rel, e := filepath.Rel(c.root, path)
		if hostfs.Local(path) == "" || e != nil || !filepath.IsLocal(rel) || rel == "." {
			r.err = errors.New("cannot qualify an index locator outside the selected native root")
			break
		}
		if _, e = observed(path, "file"); e != nil && !errors.Is(e, os.ErrNotExist) {
			r.err = e
			break
		}
		key := legacy.PathSpelling(path)
		r.indexed[key] = append(r.indexed[key], owner)
	}
	return r
}
func (c *catalog) exclusiveLocator(id string) error {
	if c.claims == nil {
		c.claims = c.collectClaims()
	}
	if c.claims.err != nil {
		return c.claims.err
	}
	if c.claims.nameConflicts[strings.ToLower(id)] {
		return errors.New("a rollout filename for the approved thread has a different session header")
	}
	for _, r := range c.rollouts[id] {
		for _, owner := range c.claims.indexed[legacy.PathSpelling(str(r["path"]))] {
			if owner != id {
				return errors.New("another index row refers to the selected rollout")
			}
		}
	}
	return nil
}

func verifiedParent(row doc, parent string) bool {
	_, p := tag(row["source"])
	return slices.Equal(p, []string{parent})
}

func (c *catalog) qualifiedFamily(root string) error {
	if len(c.parents[root]) > 0 {
		return errors.New("the selected thread has an external or cyclic parent")
	}
	members := append([]string{root}, c.descendants(root)...)
	for _, id := range members {
		row, rs := c.rows[id], c.rollouts[id]
		if len(rs) != 1 || row == nil || len(c.legacy[id]) != 0 || !canonicalRollout(c.root, id, str(rs[0]["path"])) || !samePath(str(row["rollout_path"]), str(rs[0]["path"])) {
			return errors.New("cascade members require one consistent index row and canonical rollout each")
		}
		if e := c.exclusiveLocator(id); e != nil {
			return e
		}
		if id == root {
			continue
		}
		parents := keys(c.parents[id])
		if len(parents) != 1 {
			return errors.New("cascade member has ambiguous physical lineage")
		}
		p := parents[0]
		if c.edgeStatus[[2]string{p, id}] != "completed" || !verifiedParent(row, p) || !verifiedParent(rs[0], p) {
			return errors.New("cascade requires matching completed native edge, index source and rollout source")
		}
	}
	return nil
}
func (z writeProof) affected(root string) []string {
	return append([]string{root}, z.cascades[root]...)
}
