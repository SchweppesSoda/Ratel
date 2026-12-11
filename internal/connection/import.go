package connection

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/paseo"
)

//go:embed t3code_session_import_rpc.cjs
var t3Bridge []byte

func paseoArgs(p doc) []string {
	if p["bundled"] != true {
		return nil
	}
	dir := filepath.Dir(str(p["executable"]))
	return []string{"--disable-warning=DEP0040", filepath.Join(dir, filepath.FromSlash(paseoRunner)), "node-script", filepath.Join(dir, filepath.FromSlash(paseoArchive)) + "/node_modules/@getpaseo/cli/dist/index.js"}
}

type productOutput struct {
	buf      bytes.Buffer
	overflow bool
}

func (w *productOutput) Write(p []byte) (int, error) {
	keep := min((1<<20)-w.buf.Len(), len(p))
	w.buf.Write(p[:keep])
	if keep < len(p) {
		w.overflow = true
	}
	return len(p), nil
}
func product(p doc, args []string, stdin []byte, seconds int) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(seconds)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, str(p["executable"]), args...)
	cmd.Dir = str(p["profile"])
	cmd.WaitDelay = time.Second
	for _, pair := range os.Environ() {
		key, _, _ := strings.Cut(pair, "=")
		upper := strings.ToUpper(key)
		if !strings.HasPrefix(upper, "NODE_") && !strings.HasPrefix(upper, "ELECTRON_") && !strings.HasPrefix(upper, "PASEO_") && !strings.HasPrefix(upper, "T3CODE_") {
			cmd.Env = append(cmd.Env, pair)
		}
	}
	if p["bundled"] == true || p["target"] == "t3code" {
		cmd.Env = append(cmd.Env, "ELECTRON_RUN_AS_NODE=1")
	}
	if p["target"] == "paseo" {
		cmd.Env = append(cmd.Env, "PASEO_NODE_ENV=production")
	} else {
		// The official CLI probes other local ports at startup unless its port is explicit.
		port, ok := intValue(obj(p["locator"])["port"])
		if !ok || port < 1 || port > 65535 {
			return nil, code("t3code_import_local_server_unverified")
		}
		cmd.Env = append(cmd.Env, "T3CODE_HOME="+str(p["profile"]), "T3CODE_HOST=127.0.0.1", "T3CODE_PORT="+strconv.FormatInt(port, 10))
	}
	var w productOutput
	cmd.Stdout = &w
	cmd.Stderr = io.Discard
	cmd.Stdin = bytes.NewReader(stdin)
	if e := cmd.Run(); e != nil {
		var exited *exec.ExitError
		if errors.As(e, &exited) && ctx.Err() == nil {
			return nil, code("import_product_request_failed")
		}
		return nil, code("import_product_request_unavailable")
	}
	if w.overflow {
		return nil, code("import_product_reply_budget_exceeded")
	}
	return w.buf.Bytes(), nil
}
func rpc(p doc, token, tag string, payload doc) (doc, error) {
	// The bridge is distributed as part of the executable and runs only in
	// the frozen product runtime. Tokens travel through stdin.
	dir, e := os.MkdirTemp("", "ratel-t3-rpc-")
	if e != nil {
		return nil, e
	}
	defer os.Remove(dir)
	path := filepath.Join(dir, "import.cjs")
	if e = os.WriteFile(path, t3Bridge, 0600); e != nil {
		return nil, e
	}
	defer os.Remove(path)
	request, e := json.Marshal(doc{"origin": obj(p["locator"])["origin"], "token": token, "tag": tag, "payload": payload})
	if e != nil {
		return nil, e
	}
	b, e := product(p, []string{path}, request, 34)
	if e != nil {
		return nil, e
	}
	v, e := hostfs.DecodeJSON(b)
	if e != nil || obj(v) == nil {
		return nil, code("import_product_reply_unverified")
	}
	return obj(v), nil
}
func importResult(p doc, status string, details doc) doc {
	scope := "exact_registry_mapping"
	if p["target"] == "t3code" {
		scope = "project_projection"
	}
	r := doc{"schema_version": "larj.claude-session-import-result.v1", "status": status, "target": p["target"], "plan_sha256": p["plan_sha256"], "verification_scope": scope}
	for k, v := range details {
		r[k] = v
	}
	return r
}
func mappingsPaseo(p doc) ([]doc, error) {
	rows, e := paseo.List(str(p["profile"]))
	if e != nil {
		return nil, code("paseo_import_registry_unverified")
	}
	out := []doc{}
	for _, row := range rows {
		if row.Provider != p["provider"] {
			continue
		}
		ids := map[string]bool{}
		for _, h := range row.References {
			if h.Kind == "id" {
				ids[h.Value] = true
			}
		}
		if row.Unknown || row.OpaqueSession || len(ids) == 0 && row.OpaqueNative {
			return nil, code("paseo_import_registry_handle_unverified")
		}
		if !ids[str(p["native_id"])] {
			continue
		}
		if len(ids) != 1 || !sameDir(row.Cwd, str(p["cwd"])) || len(out) > 0 {
			return nil, code("paseo_import_registry_handle_conflict")
		}
		if !uuid.MatchString(row.ID) {
			return nil, code("paseo_import_agent_id_unverified")
		}
		out = append(out, doc{"agent_id": row.ID, "native_id": p["native_id"], "provider": p["provider"], "archived": row.Archived})
	}
	return out, nil
}
func observeImport(p doc) ([]doc, error) {
	target, profile, cwd := str(p["target"]), str(p["profile"]), str(p["cwd"])
	current, e := dirID(profile)
	if e != nil || !equalJSON(current, p["profile_identity"]) {
		return nil, code("import_target_identity_changed")
	}
	current, e = dirID(cwd)
	if e != nil || !equalJSON(current, p["cwd_identity"]) {
		return nil, code("import_target_identity_changed")
	}
	rel, pattern := "server-id", serverID
	if target == "t3code" {
		rel, pattern = "userdata/environment-id", recordID
	}
	id, e := readID(profile, rel, pattern)
	if e != nil || id != p["profile_id"] {
		return nil, code("import_target_identity_changed")
	}
	proof, claude, e := providerEvidence(target, profile, str(p["provider"]))
	if e != nil || !equalJSON(proof, p["settings"]) || !equalJSON(claude, p["claude"]) {
		return nil, code("import_target_provider_changed")
	}
	if target == "t3code" {
		return t3Mappings(profile, str(p["project_id"]), cwd)
	}
	return mappingsPaseo(p)
}
func verifyImport(p doc) doc {
	rows, e := observeImport(p)
	if e != nil {
		return importResult(p, "unknown", doc{"code": "import_verification_unavailable"})
	}
	status := "not_observed"
	if len(rows) > 0 {
		status = "observed"
		if p["target"] == "paseo" && rows[0]["archived"] == true {
			status = "archived"
		}
	}
	return importResult(p, status, doc{"mappings": rows})
}
func runPaseo(p doc) (doc, error) {
	before, e := mappingsPaseo(p)
	firstImport := e != nil && missingPaseoRegistry(p)
	if e != nil && !firstImport {
		return nil, e
	}
	if len(before) > 0 {
		if before[0]["archived"] == true {
			return nil, code("paseo_import_archived_restore_requires_separate_scope")
		}
		return importResult(p, "already_imported", doc{"mappings": before}), nil
	}
	base := paseoArgs(p)
	b, e := product(p, append(slices.Clone(base), "import", "--help"), nil, 20)
	if e != nil {
		return nil, e
	}
	flags := strings.Fields(string(b))
	for _, flag := range []string{"--provider", "--cwd", "--home", "--json"} {
		if !slices.Contains(flags, flag) {
			return nil, code("paseo_import_interface_unverified")
		}
	}
	current, e := locator("paseo", str(p["profile"]), str(p["profile_id"]))
	if e != nil || !equalJSON(current, p["locator"]) {
		return nil, code("import_preflight_changed")
	}
	if firstImport {
		if e := confirmPaseoFirstImport(p); e != nil {
			return nil, e
		}
	}
	b, e = product(p, append(base, "import", str(p["native_id"]), "--provider", str(p["provider"]), "--cwd", str(p["cwd"]), "--home", str(p["profile"]), "--json"), nil, 60)
	reply, de := hostfs.DecodeJSON(b)
	r := obj(reply)
	after, ae := observeImport(p)
	if e != nil || de != nil || ae != nil || len(after) != 1 || after[0]["archived"] == true || r["agentId"] != after[0]["agent_id"] || r["provider"] != p["provider"] || !sameDir(str(r["cwd"]), str(p["cwd"])) {
		if ae != nil {
			after = []doc{}
		}
		return importResult(p, "unknown", doc{"code": "paseo_import_outcome_unverified", "mappings": after}), nil
	}
	return importResult(p, "imported", doc{"mappings": after}), nil
}
func importedPlan(path string) (doc, error) {
	p, e := readPlan(path)
	if e != nil {
		return nil, e
	}
	if p["schema_version"] != importSchema || p["status"] != "ready" {
		return nil, code("import_plan_invalid")
	}
	keys := strings.Fields("schema_version status target executable runtime profile profile_identity cwd cwd_identity profile_id locator version scope settings claude plan_sha256")
	switch p["target"] {
	case "paseo":
		keys = append(keys, "bundled", "provider", "native_id", "native_transcript")
	case "t3code":
		keys = append(keys, "project_id", "may_include_other_engines")
	default:
		return nil, code("import_plan_invalid")
	}
	if len(keys) != len(p) {
		return nil, code("import_plan_invalid")
	}
	for _, k := range keys {
		if _, ok := p[k]; !ok {
			return nil, code("import_plan_invalid")
		}
	}
	h, e := importHash(p)
	if e != nil || h != p["plan_sha256"] {
		return nil, code("import_plan_digest_mismatch")
	}
	return p, nil
}
func importCommand(action string, get func(string) string) (doc, error) {
	if action == "prepare" {
		target, provider, id, native := get("target"), get("provider"), get("native_id"), get("native_transcript")
		if provider == "" {
			provider = "claude-cindy"
		}
		if target == "paseo" {
			if native == "" || id == "" || get("project_id") != "" {
				return nil, code("paseo_import_exact_transcript_required")
			}
		} else {
			if native != "" || id != "" {
				return nil, code("t3code_import_exact_session_unsupported")
			}
			id = get("project_id")
			if id == "" || provider != "claude-cindy" {
				return nil, code("t3code_import_project_scope_required")
			}
		}
		p, e := buildImport(target, get("executable"), get("profile"), get("project"), id, native, provider)
		if e != nil {
			return nil, e
		}
		path := get("out")
		dir, e := observe(filepath.Dir(path), "plan_parent", "dir")
		if e != nil {
			return nil, e
		}
		b, e := json.MarshalIndent(p, "", "  ")
		if e != nil {
			return nil, e
		}
		if len(b) >= limit {
			return nil, code("connection_io_or_plan_invalid")
		}
		if _, e = hostfs.PublishNew(path, dir.id, append(b, '\n')); e != nil {
			return nil, e
		}
		return p, nil
	}
	p, e := importedPlan(get("plan"))
	if e != nil {
		return nil, e
	}
	if action == "verify" {
		return verifyImport(p), nil
	}
	if get("approve") != p["plan_sha256"] {
		return nil, code("import_plan_approval_required")
	}
	target := str(p["target"])
	id := str(p["native_id"])
	if target == "t3code" {
		if get("accept_project_history") != "true" {
			return nil, code("t3code_import_project_history_approval_required")
		}
		id = str(p["project_id"])
	}
	current, e := buildImport(target, str(p["executable"]), str(p["profile"]), str(p["cwd"]), id, str(obj(p["native_transcript"])["path"]), str(p["provider"]))
	if e != nil {
		return nil, e
	}
	if !equalJSON(p, current) {
		return nil, code("import_preflight_changed")
	}
	if target == "t3code" {
		return runT3(p)
	}
	return runPaseo(p)
}
func Import(action string, opts map[string][]string) (doc, int) {
	get := func(k string) string {
		a := opts[k]
		if len(a) == 0 {
			return ""
		}
		return a[len(a)-1]
	}
	r, e := importCommand(action, get)
	if e != nil {
		c, ok := e.(code)
		if !ok {
			c = "connection_io_or_plan_invalid"
		}
		status := "blocked"
		if c == "t3code_import_preflight_and_session_revoke_unverified" {
			status = "unknown"
		}
		return doc{"schema_version": "larj.connection-error.v1", "status": status, "code": string(c)}, 1
	}
	if slices.Contains([]string{"blocked", "error", "unknown", "partial", "not_observed", "archived"}, str(r["status"])) {
		return r, 1
	}
	return r, 0
}
