package connection

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	_ "modernc.org/sqlite"
)

func t3Locator(profile string) (doc, error) {
	_, d, e := importObject(profile, "userdata/server-runtime.json")
	if e != nil {
		return nil, e
	}
	u, e := url.Parse(str(d["origin"]))
	pid, ok := intValue(d["pid"])
	port, pok := intValue(d["port"])
	v, _ := intValue(d["version"])
	_, start := d["startedAt"].(string)
	if e != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" || !pok || port < 1 || port > 65535 || u.Port() != strconv.FormatInt(port, 10) || !ok || pid <= 0 || v != 1 || !start || str(d["ownerId"]) == "" || !textVersion(str(d["serverVersion"])) {
		return nil, code("t3code_import_local_server_unverified")
	}
	for _, key := range []string{"devUrl", "managedPolicy"} {
		if x := d[key]; x != nil && x != "" && x != false {
			return nil, code("t3code_import_local_server_unverified")
		}
	}
	return doc{"pid": d["pid"], "origin": d["origin"], "port": d["port"], "startedAt": d["startedAt"], "serverVersion": d["serverVersion"], "ownerId": d["ownerId"]}, nil
}

const projections = "orchestration_v2_projection_"

func t3Mappings(profile, id, cwd string) ([]doc, error) {
	dbPath := filepath.Join(profile, "userdata", "statev2.sqlite")
	var before hostfs.IdentityInfo
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		path := dbPath + suffix
		meta := hostfs.NewProbe().Inspect(path, "T3 projection", "file")
		if suffix != "" && meta.Status == "missing" {
			continue
		}
		if meta.Info == nil || meta.Info.Size() > 512<<20 {
			return nil, code("t3code_import_project_projection_unverified")
		}
		i, ok := hostfs.Identity(path, meta.Info)
		if !ok || i.Links != 1 {
			return nil, code("t3code_import_project_projection_unverified")
		}
		if suffix == "" {
			before = i
		}
	}
	path := filepath.ToSlash(dbPath)
	if runtime.GOOS == "windows" {
		path = "/" + path
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: url.Values{"mode": {"ro"}, "_pragma": {"query_only=on", "trusted_schema=off", "busy_timeout=3000"}}.Encode()}
	db, e := sql.Open("sqlite", u.String())
	if e != nil {
		return nil, e
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	for _, table := range []string{"projection_projects", projections + "threads", projections + "provider_threads"} {
		var typ string
		if e = tx.QueryRowContext(ctx, "SELECT type FROM sqlite_schema WHERE name=?", table).Scan(&typ); e != nil || typ != "table" {
			return nil, code("t3code_import_project_projection_unverified")
		}
	}
	rows, e := tx.QueryContext(ctx, "SELECT workspace_root FROM projection_projects WHERE project_id=? AND deleted_at IS NULL LIMIT 2", id)
	if e != nil {
		return nil, e
	}
	var pathValue string
	if !rows.Next() || rows.Scan(&pathValue) != nil || rows.Next() || rows.Err() != nil || !sameDir(pathValue, cwd) {
		rows.Close()
		return nil, code("t3code_import_project_unverified")
	}
	rows.Close()
	const query = `SELECT t.thread_id,p.driver,p.provider_instance_id,json_extract(p.payload_json,'$.nativeThreadRef.nativeId')
FROM orchestration_v2_projection_threads t JOIN orchestration_v2_projection_provider_threads p ON p.thread_id=t.thread_id
WHERE t.project_id=? AND t.deleted_at IS NULL AND t.thread_id LIKE 'import:%'
AND json_extract(p.payload_json,'$.nativeThreadRef.strength')='strong' AND json_extract(p.payload_json,'$.nativeThreadRef.driver')=p.driver
ORDER BY t.thread_id,p.provider_thread_id LIMIT 1001`
	rows, e = tx.QueryContext(ctx, query, id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []doc{}
	seen := map[[4]string]bool{}
	for n := 0; rows.Next(); n++ {
		if n >= 1000 {
			return nil, code("t3code_import_project_projection_budget_exceeded")
		}
		var r [4]string
		if e = rows.Scan(&r[0], &r[1], &r[2], &r[3]); e != nil {
			return nil, e
		}
		if !recordID.MatchString(r[0]) || !recordID.MatchString(r[2]) || (r[1] != "pi" && r[1] != "claudeAgent" && r[1] != "codex") || (r[1] == "pi" && hostfs.Local(r[3]) == "") || (r[1] != "pi" && !recordID.MatchString(r[3])) {
			return nil, code("t3code_import_project_projection_unverified")
		}
		if !seen[r] {
			out = append(out, doc{"thread_id": r[0], "driver": r[1], "provider_instance_id": r[2], "native_id": r[3]})
			seen[r] = true
		}
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	fi, e := os.Lstat(dbPath)
	if e != nil {
		return nil, e
	}
	after, ok := hostfs.Identity(dbPath, fi)
	if !ok || before.Device != after.Device || before.File != after.File {
		return nil, code("t3code_import_project_database_replaced")
	}
	return out, nil
}

func t3CLI(p doc, args ...string) ([]byte, error) {
	exe := str(p["executable"])
	entry := filepath.Join(filepath.Dir(exe), filepath.FromSlash(rpcArchive)) + "/apps/server/dist/bin.mjs"
	argv := append([]string{entry}, args...)
	argv = append(argv, "--base-dir", str(p["profile"]))
	return product(p, argv, nil, 20)
}
func t3Candidate(scan, p doc) error {
	if v, ok := scan["truncated"]; ok && v != false {
		return code("t3code_import_scan_incomplete")
	}
	list, ok := scan["candidates"].([]any)
	if !ok {
		return code("t3code_import_scan_incomplete")
	}
	var matches []doc
	for _, v := range list {
		d := obj(v)
		if _, ok := d["path"].(string); !ok {
			return code("t3code_import_scan_unverified")
		}
		if sameDir(str(d["path"]), str(p["cwd"])) {
			matches = append(matches, d)
		}
	}
	if len(matches) != 1 {
		return code("t3code_import_project_candidates_unverified")
	}
	m := matches[0]
	n, ok := intValue(m["threadCount"])
	a, _ := m["sources"].([]any)
	has := false
	for _, v := range a {
		if v == "claudeAgent" {
			has = true
		}
	}
	if !ok || n < 1 || !has {
		return code("t3code_import_project_candidates_unverified")
	}
	if id, ok := m["projectId"]; ok && id != p["project_id"] {
		return code("t3code_import_project_candidates_unverified")
	}
	return nil
}
func runT3(p doc) (result doc, err error) {
	raw, e := t3CLI(p, "auth", "session", "issue", "--ttl", "2m", "--label", "janitor session import", "--scope", "orchestration:read", "--scope", "orchestration:operate", "--json")
	value, de := hostfs.DecodeJSON(raw)
	session := obj(value)
	if e != nil || de != nil || !recordID.MatchString(str(session["sessionId"])) {
		return importResult(p, "unknown", doc{"code": "t3code_import_session_issuance_unverified", "requested_session_ttl_seconds": 120}), nil
	}
	defer func() {
		if _, e := t3CLI(p, "auth", "session", "revoke", str(session["sessionId"])); e != nil {
			if result == nil {
				err = code("t3code_import_preflight_and_session_revoke_unverified")
			} else {
				result["warnings"] = []string{"t3code_import_temporary_session_revoke_unverified"}
			}
		}
	}()
	token := str(session["token"])
	if token == "" || len(token) > 8192 {
		return nil, code("t3code_import_temporary_session_unverified")
	}
	check := func() error {
		locator, e := t3Locator(str(p["profile"]))
		if e != nil || !equalJSON(locator, p["locator"]) {
			return code("import_preflight_changed")
		}
		return nil
	}
	if e = check(); e != nil {
		return nil, e
	}
	scan, e := rpc(p, token, "agentSessions.scan", doc{})
	if e != nil {
		return nil, e
	}
	if e = t3Candidate(scan, p); e != nil {
		return nil, e
	}
	if e = check(); e != nil {
		return nil, e
	}
	before, e := observeImport(p)
	if e != nil {
		return nil, e
	}
	reply, e := rpc(p, token, "agentSessions.import", doc{"projectId": p["project_id"], "expectedWorkspaceRoot": p["cwd"]})
	unknown := func() doc {
		observed := verifyImport(p)
		m := observed["mappings"]
		if m == nil {
			m = []doc{}
		}
		return importResult(p, "unknown", doc{"code": "t3code_import_outcome_unverified", "mappings": m})
	}
	added, ok := intValue(reply["importedCount"])
	skipped, sok := intValue(reply["skippedCount"])
	if e != nil || !ok || added < 0 || !sok || skipped < 0 {
		return unknown(), nil
	}
	after, e := observeImport(p)
	if e != nil {
		return unknown(), nil
	}
	have := func(list []doc, row doc) bool {
		for _, v := range list {
			if equalJSON(v, row) {
				return true
			}
		}
		return false
	}
	for _, v := range before {
		if !have(after, v) {
			return unknown(), nil
		}
	}
	newRows := []doc{}
	for _, v := range after {
		if !have(before, v) {
			newRows = append(newRows, v)
		}
	}
	if int64(len(newRows)) > added || added > 0 && len(after) == 0 {
		return unknown(), nil
	}
	status := "not_observed"
	switch {
	case skipped > 0:
		status = "partial"
	case len(newRows) > 0:
		status = "imported"
	case len(after) > 0:
		status = "observed"
	}
	return importResult(p, status, doc{"imported_count": added, "skipped_count": skipped, "new_mappings": newRows, "mappings": after}), nil
}
