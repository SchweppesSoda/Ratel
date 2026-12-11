package orcarecords

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

const orcaWriterSQL = "ce85eb299b40448d296c2247088c656c2d54fbea213566b5d5c313a06c233c6a"

func profileSchema(schema string) bool {
	return schema == orcaProfileSQL || schema == orcaPartsSQL || schema == orcaWriterSQL
}

func (s *jointSnapshot) prepareProfiles() error {
	if e := s.profile(s.root, "", true); e != nil {
		return e
	}
	for _, id := range controllerKeys(s.profiles) {
		dir := filepath.Join(s.root, "profiles", id)
		if e := s.profile(dir, id, asControllerDoc(s.profiles[id])["active"] == true); e != nil {
			return e
		}
	}
	return nil
}

func (s *jointSnapshot) profile(dir, id string, active bool) error {
	paths, code := listDir(dir)
	if code != "present" {
		return errors.New("orca_joint_profile_directory_unavailable")
	}
	hashes := map[string]string{}
	var backups []string
	db, marker, current := false, false, false
	for _, p := range paths {
		name := filepath.Base(p)
		switch {
		case name == profileDB:
			db = true
		case name == profileDB+".authority":
			raw, e := s.file(p)
			if e != nil || string(raw) != "sqlite\n" {
				return errors.New("orca_joint_sqlite_authority_unverified")
			}
			marker = true
		case profileBackup.MatchString(name):
			backups = append(backups, p)
		case controllerProfileJSON.MatchString(name):
			current = current || name == "orca-data.json"
			raw, e := s.file(p)
			if e != nil {
				return e
			}
			m, e := jointObject(raw)
			if e != nil {
				return e
			}
			if e = s.observe(m, p, id, active, 0); e != nil {
				return e
			}
			if s.readOnly {
				digest := hashController(raw)
				hashes[digest] = digest
				continue
			}
			before := compact(m)
			if e = s.project(m, active); e != nil {
				return e
			}
			if after := compact(m); after != before {
				if after == "" {
					return errors.New("orca_joint_invalid_profile_serialization")
				}
				s.replace(p, []byte(after))
			}
			hashes[hashController(raw)] = text(s.files[p].before["expected_sha256"])
		}
	}
	if id == "" {
		if !current && len(hashes) != 0 && len(s.profiles) == 0 {
			return errors.New("orca_joint_missing_authoritative_profile")
		}
		return nil
	}
	if !db && (marker || len(backups) > 0 || !current) {
		return errors.New("orca_joint_missing_authoritative_profile")
	}
	profile := asControllerDoc(s.profiles[id])
	profile["authority"] = "json"
	if !db {
		return nil
	}
	profile["authority"] = "sqlite"
	main := filepath.Join(dir, profileDB)
	for _, path := range append(backups, main) {
		if _, e := s.file(path); e != nil {
			return e
		}
		e := s.database(path, 3, func(ctx context.Context, tx *sql.Tx, schema string) error {
			return s.editDocuments(ctx, tx, path, id, schema, active, hashes)
		})
		if e != nil {
			return e
		}
	}
	return nil
}

type profileDocument struct {
	digest, canonical string
	revision          int64
	split             bool
}

func (s *jointSnapshot) editDocuments(ctx context.Context, tx *sql.Tx, path, id, schema string, active bool, hashes map[string]string) error {
	var owner, revision string
	var pending sql.NullString
	var count int
	if e := tx.QueryRowContext(ctx, `SELECT count(*),max(CASE WHEN key='profile_id' THEN value END),
        max(CASE WHEN key='revision' THEN value END),max(CASE WHEN key='legacy_json_acceptance' THEN value END)
        FROM profile_state_meta`).Scan(&count, &owner, &revision, &pending); e != nil || owner != id || count != 2 && !pending.Valid || count != 3 && pending.Valid {
		return errors.New("orca_joint_profile_owner_unverified")
	}
	rev, e := strconv.ParseInt(revision, 10, 64)
	if e != nil || rev < 1 || rev >= 1<<53-1 || strconv.FormatInt(rev, 10) != revision {
		return errors.New("orca_joint_profile_revision_unverified")
	}
	files := s.files[path].before
	files["revision"], files["expected_revision"] = rev, rev
	state := doc{}
	documents := map[string]profileDocument{}
	rows, e := tx.QueryContext(ctx, "SELECT domain,payload,domain_version,revision,updated_at,content_hash FROM profile_state_documents ORDER BY domain")
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var domain, payload, digest string
		var version, r, updated int64
		if e = rows.Scan(&domain, &payload, &version, &r, &updated, &digest); e != nil {
			return e
		}
		v, e := hostfs.DecodeJSON([]byte(payload))
		if e != nil || domain == "" || version != 1 || r < 1 || r > rev || updated < 0 || hashController([]byte(payload)) != digest {
			return errors.New("orca_joint_profile_content_unverified")
		}
		state[domain] = v
		documents[domain] = profileDocument{digest: digest, canonical: compact(v), revision: r}
	}
	if e = rows.Err(); e != nil {
		return e
	}
	if e = s.checkAutomation(ctx, tx, rev); e != nil {
		return e
	}
	if schema != orcaProfileSQL {
		if e = checkParts(ctx, tx, state, documents, rev); e != nil {
			return e
		}
	}
	if e = s.observe(state, path, id, active, rev); e != nil {
		return e
	}
	if s.readOnly {
		if pending.Valid {
			_, e = legacyAcceptance(pending.String, hashes, rev)
		}
		return e
	}
	if e = s.project(state, active); e != nil {
		return e
	}
	changed := false
	for _, key := range controllerKeys(state) {
		d := documents[key]
		payload := compact(state[key])
		if payload == d.canonical {
			continue
		}
		if payload == "" {
			return errors.New("orca_joint_invalid_profile_payload")
		}
		digest := hashController([]byte(payload))
		res, e := tx.ExecContext(ctx, `UPDATE profile_state_documents SET payload=?,revision=?,updated_at=?,content_hash=?
            WHERE domain=? AND content_hash=? AND revision=?`, payload, rev+1, s.timestamp, digest, key, d.digest, d.revision)
		if e != nil {
			return e
		}
		if n, e := res.RowsAffected(); e != nil || n != 1 {
			return errors.New("orca_joint_stale_document")
		}
		if d.split {
			if e = writeParts(ctx, tx, key, state[key], digest, rev+1, s.timestamp); e != nil {
				return e
			}
		}
		changed = true
	}
	if pending.Valid {
		accepted, e := legacyAcceptance(pending.String, hashes, rev)
		if e != nil {
			return e
		}
		if accepted != "" {
			if _, e = tx.ExecContext(ctx, "UPDATE profile_state_meta SET value=? WHERE key='legacy_json_acceptance'", accepted); e != nil {
				return e
			}
			changed = true
		}
	}
	if !changed {
		return nil
	}
	res, e := tx.ExecContext(ctx, "UPDATE profile_state_meta SET value=? WHERE key='revision' AND value=?", strconv.FormatInt(rev+1, 10), revision)
	if e != nil {
		return e
	}
	if n, e := res.RowsAffected(); e != nil || n != 1 {
		return errors.New("orca_joint_stale_profile_revision")
	}
	files["expected_revision"] = rev + 1
	return nil
}

// Split automation runs are independent restore sources. Validate their
// aggregate and never rewrite a run to make a referenced session eligible.
func (s *jointSnapshot) checkAutomation(ctx context.Context, tx *sql.Tx, rev int64) error {
	invalid := errors.New("orca_joint_unverified_automation_projection")
	var domain, presence, digest string
	var version, r, stamp, count int64
	if e := tx.QueryRowContext(ctx, `SELECT domain,presence,domain_version,revision,updated_at,content_hash,
        (SELECT count(*) FROM profile_state_automation_runs_meta) FROM profile_state_automation_runs_meta`).Scan(
		&domain, &presence, &version, &r, &stamp, &digest, &count); e != nil || count != 1 || domain != "automationRuns" ||
		version != 1 || r < 0 || r > rev || stamp < 0 {
		return invalid
	}
	rows, e := tx.QueryContext(ctx, "SELECT run_id,ordinal,payload,content_hash,revision,updated_at FROM profile_state_automation_runs ORDER BY ordinal")
	if e != nil {
		return e
	}
	defer rows.Close()
	var runs []string
	for rows.Next() {
		var id, payload, hash string
		var ordinal, revision, updated int64
		if e = rows.Scan(&id, &ordinal, &payload, &hash, &revision, &updated); e != nil || presence != "array" ||
			id == "" || ordinal != int64(len(runs)) || revision < 1 || revision > r || updated < 0 ||
			revision == r && updated != stamp || hashController([]byte(payload)) != hash {
			return invalid
		}
		run, e := jointObject([]byte(payload))
		if e != nil || run["id"] != id || s.readOnly && s.restore.protected(run) || !s.readOnly && s.references(run) {
			return errors.New("orca_joint_protected_automation_run")
		}
		runs = append(runs, payload)
	}
	if e = rows.Err(); e != nil {
		return e
	}
	switch {
	case presence == "document" && r == 0 && stamp == 0 && digest == "":
	case presence == "absent" && r > 0 && digest == "":
	case presence == "null" && r > 0 && digest == hashController([]byte("null")):
	case presence == "array" && r > 0 && digest == hashController([]byte("["+strings.Join(runs, ",")+"]")):
	default:
		return invalid
	}
	return nil
}

func legacyAcceptance(raw string, hashes map[string]string, rev int64) (string, error) {
	m, e := jointObject([]byte(raw))
	if e != nil || !controllerFields(m, "jsonHash", "acceptedRevision", "pending") {
		return "", errors.New("orca_joint_json_acceptance_unverified")
	}
	pairs := []doc{m}
	if p, ok := m["pending"]; ok {
		next := asControllerDoc(p)
		if !controllerFields(next, "jsonHash", "acceptedRevision") {
			return "", errors.New("orca_joint_pending_acceptance_unverified")
		}
		pairs = append(pairs, next)
	}
	changed := false
	var prior int64
	for _, pair := range pairs {
		old := text(pair["jsonHash"])
		n, ok := integer(pair["acceptedRevision"], 1)
		if !ok || n > rev || n < prior || hashes[old] == "" {
			return "", errors.New("orca_joint_json_restore_source_unverified")
		}
		prior = n
		changed = changed || hashes[old] != old
		pair["jsonHash"], pair["acceptedRevision"] = hashes[old], rev+1
	}
	if !changed {
		return "", nil
	}
	return compact(m), nil
}
