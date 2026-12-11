package cindyrecords

import (
	"path/filepath"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// Cache pending writes for a single inventory or planning pass. Cindy writes
// the temporary before taking the per-thread lock, so absence of that lock
// alone does not establish that the original location is settled.
type cindyLocationReader map[string]map[string]bool

func (r cindyLocationReader) checkPending(dir, id string) error {
	pending, ok := r[dir]
	if !ok {
		pending = map[string]bool{}
		probe := hostfs.NewProbe()
		for _, path := range probe.Children(dir, "Cindy thread locations", maxRows) {
			name := strings.ToLower(filepath.Base(path))
			thread, tail, found := strings.Cut(name, ".json.")
			if found && (tail == "lock" || strings.HasSuffix(tail, ".tmp")) {
				pending[thread] = true
			}
		}
		if len(probe.Issues) != 0 {
			return bad("cindy_thread_location_directory_unqualified")
		}
		r[dir] = pending
	}
	if pending[id] {
		return bad("cindy_thread_location_busy")
	}
	return nil
}

// Cindy can store a rollout in one home and its SQLite row in another.
// Read the owner's location index without invoking Cindy's repair-on-resume.
func (r cindyLocationReader) read(n namespace, id string) (doc, error) {
	digest := cindyOwnerDigest(n)
	if digest == "" {
		return nil, nil
	}
	if !cindyThreadID.MatchString(id) {
		return nil, bad("cindy_thread_location_id_unqualified")
	}
	path := filepath.Join(n.root, "codex-accounts", digest, "thread-index", "locations", id+".json")
	probe := hostfs.NewProbe()
	seen := probe.Inspect(path, "Cindy", "file")
	if seen.Status != "missing" && seen.Info == nil {
		return nil, bad("cindy_thread_location_unqualified")
	}
	guard := path
	for probe.Inspect(filepath.Dir(guard), "Cindy", "dir").Status == "missing" {
		guard = filepath.Dir(guard)
	}
	parent, err := cindyID(filepath.Dir(guard), "dir")
	if err != nil {
		return nil, err
	}
	witness := doc{"path": path, "guard": guard, "parent_identity": parent}
	if guard == path {
		if err := r.checkPending(filepath.Dir(guard), id); err != nil {
			return nil, err
		}
	}
	if seen.Status == "missing" {
		witness["absent"] = true
		return witness, nil
	}
	file, err := cindyID(path, "file")
	if err != nil {
		return nil, err
	}
	raw, err := hostfs.ReadMetadata(path, seen.Info, 64<<10)
	if err != nil {
		return nil, err
	}
	v, err := hostfs.DecodeJSON(raw)
	entry := cindyObj(v)
	rollout := hostfs.Local(str(entry["path"]))
	if err != nil || entry["threadId"] != id || rollout == "" {
		return nil, bad("cindy_thread_location_unqualified")
	}
	// A changed record format can carry ownership data that this writer
	// does not understand. Keep it for its original writer.
	for key := range entry {
		if key != "threadId" && key != "path" && key != "sqliteHome" {
			return nil, bad("cindy_thread_location_unknown_field")
		}
	}
	var history string
	for dir := filepath.Dir(rollout); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if name := filepath.Base(dir); name == "sessions" || name == "archived_sessions" {
			history = filepath.Dir(dir)
			break
		}
	}
	if history == "" {
		return nil, bad("cindy_thread_location_history_unqualified")
	}
	sqlite := history
	if value, ok := entry["sqliteHome"]; ok {
		sqlite = hostfs.Local(str(value))
		if sqlite == "" {
			return nil, bad("cindy_thread_location_sqlite_unqualified")
		}
	}
	witness["sha256"], witness["identity"] = sum(raw), file
	witness["rollout"], witness["history_home"], witness["sqlite_home"] = rollout, history, sqlite
	return witness, nil
}

func locationMatchesStore(n namespace, index doc) bool {
	return index == nil || index["absent"] == true || (cindyPathMatches(str(index["history_home"]), n.home, "dir") &&
		cindyPathMatches(str(index["sqlite_home"]), n.home, "dir"))
}

func locationMatchesCatalog(n namespace, index, row doc) bool {
	files, _ := row["rollouts"].([]doc)
	if len(files) != 1 || !locationMatchesStore(n, index) {
		return false
	}
	rollout := str(files[0]["path"])
	indexed := str(cindyObj(row["thread_index"])["rollout_path"])
	if !filepath.IsAbs(indexed) {
		if !filepath.IsLocal(indexed) {
			return false
		}
		indexed = n.home + string(filepath.Separator) + indexed
	}
	return cindyPathMatches(hostfs.Local(indexed), rollout, "file") &&
		(index == nil || index["absent"] == true || cindyPathMatches(str(index["rollout"]), rollout, "file"))
}
