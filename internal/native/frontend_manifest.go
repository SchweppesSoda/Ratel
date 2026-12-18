package native

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/t3schema"
)

const migrationSuffix = ".migration-runtime.json"

var migrationName = regexp.MustCompile(`^[0-9]{4}_[A-Za-z0-9_-]+\.sql$`)

// Cindy's manifest is a list of migration code identities. A filename
// alone cannot establish that an independent file is free of handles.
func migrationEvidence(path string) (doc, error) {
	proof, raw, err := fileImage(path, 1<<20)
	if err != nil {
		return nil, err
	}
	v, err := hostfs.DecodeJSON(raw)
	m, _ := v.(doc)
	rows, _ := m["migrations"].([]any)
	n, ok := m["legacyBaselineVersion"].(json.Number)
	baseline, e := n.Int64()
	if err != nil || len(m) != 3 || m["version"] != json.Number("1") || !ok || e != nil || baseline < -1 || len(rows) == 0 || len(rows) > 10000 {
		return nil, unproven
	}
	prev := -1
	for _, item := range rows {
		row, _ := item.(doc)
		name := str(row["fileName"])
		if len(row) != 4 || !migrationName.MatchString(name) || !digestName.MatchString(str(row["sqlHash"])) {
			return nil, unproven
		}
		seq, _ := strconv.Atoi(name[:4])
		if seq <= prev || row["seq"] != json.Number(strconv.Itoa(seq)) {
			return nil, unproven
		}
		if script, ok := row["scriptHash"]; !ok || script != nil && !digestName.MatchString(str(script)) {
			return nil, unproven
		}
		prev = seq
	}
	if baseline > int64(prev) {
		return nil, unproven
	}
	proof["migrations"] = len(rows)
	return proof, nil
}

// The T3 owner lock has a separate lifetime from statev2.sqlite. Only
// recognize the released, zero-page form and an optional inert sector.
func idleOwner(dir string) (doc, error) {
	path := filepath.Join(dir, "server-owner.sqlite")
	owner, _, err := fileImage(path, 0)
	if err != nil {
		return nil, unproven
	}
	files := doc{path: owner}
	path += "-journal"
	journal, raw, err := fileImage(path, 512)
	if errors.Is(err, os.ErrNotExist) {
		return files, nil
	}
	if err != nil || !t3schema.InertOwnerJournal(raw) {
		return nil, unproven
	}
	files[path] = journal
	return files, nil
}
