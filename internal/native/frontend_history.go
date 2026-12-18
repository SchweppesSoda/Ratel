package native

import (
	"context"
	"database/sql"
	"io"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

var providerSegment = regexp.MustCompile("^[a-z0-9_-]{1,40}$")
var privateRolloutDir = regexp.MustCompile("^(sessions|archived_sessions)(/[0-9]{4}(/[0-9]{2}(/[0-9]{2})?)?)?$")

func localHistoryMember(rel string) int {
	if rel == "codex-accounts" {
		return protectedDir
	}
	if rel == "cindy.db"+migrationSuffix {
		return 1 << 20
	}
	if base, role := sqliteMemberRole(rel); cindyStoreName.MatchString(base) && role != "journal" && (role == "database" || !strings.Contains(base, ".bak.")) {
		return 32 << 20
	}
	home, leaf, _ := strings.Cut(rel, "/")
	switch home {
	case "codex-home":
	case "codex-accounts":
		key, rest, _ := strings.Cut(leaf, "/")
		if !digestName.MatchString(key) {
			return rejectedMember
		}
		if rest == "" {
			return protectedDir
		}
		name, sub, _ := strings.Cut(rest, "/")
		if name == "thread-index" {
			if sub == "" || sub == "locations" {
				return protectedDir
			}
			if id, ok := strings.CutPrefix(sub, "locations/"); ok && strings.HasSuffix(id, ".json") && IsThreadID(strings.TrimSuffix(id, ".json")) {
				return 64 << 10
			}
			return rejectedMember
		}
		if !providerSegment.MatchString(name) {
			return rejectedMember
		}
		leaf = sub
	default:
		return rejectedMember
	}
	switch leaf {
	case "":
		return protectedDir
	case "state_5.sqlite", "state_5.sqlite-wal", "state_5.sqlite-shm":
		return 32 << 20
	case "session_index.jsonl":
		return 16 << 20
	case "auth.json":
		return opaqueMember
	}
	if privateRolloutDir.MatchString(leaf) {
		return protectedDir
	}
	dir, name := filepath.ToSlash(filepath.Dir(leaf)), filepath.Base(leaf)
	if privateRolloutDir.MatchString(dir) && strings.HasPrefix(name, "rollout-") && strings.HasSuffix(name, ".jsonl") {
		return 32 << 20
	}
	return rejectedMember
}

// Only local, idle histories are eligible. Never consult the current login
// or retrieve chat content. A switch is a separate historical locator.
func localSessions(ctx context.Context, tx *sql.Tx, ids map[string]string) error {
	if err := cindyCatalog(ctx, tx, true); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT sdk_session_id,coalesce(provider_id,''),agent_kind='codex' AND remote_host_id IS NULL AND agent_device_id IS NULL
 AND (provider_id IS NULL OR (typeof(provider_id)='text' AND length(provider_id)>0))
 AND active_turn_pid IS NULL AND active_turn_started_at IS NULL AND source='desktop'
 AND status='active' AND scheduled_model_baseline IS NULL AND orca_role IS NULL
 AND orca_remote_lead IS NULL AND im_bot_context_id IS NULL AND im_channel IS NULL AND side_chat_close_pending=0
 AND feishu_open_id IS NULL AND feishu_bot_app_id IS NULL AND im_user_id IS NULL AND im_default_route IS NULL
 FROM sessions
 UNION ALL SELECT json_extract(content,'$.fromSdkSessionId'),'',json_extract(content,'$.fromAgentKind')='codex'
 AND (SELECT count(*)=2 AND count(DISTINCT key)=2 FROM json_each(content))
 AND EXISTS(SELECT 1 FROM sessions s WHERE s.id=messages.session_id)
 FROM messages WHERE role='agent_switch'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, provider string
		var ok bool
		if rows.Scan(&id, &provider, &ok) != nil || !ok || !IsThreadID(id) || len(ids) > 4096 || provider != "" && (!providerSegment.MatchString(provider) || provider == "thread-index" || ids[id] != "" && ids[id] != provider) {
			return unproven
		}
		if ids[id] == "" {
			ids[id] = provider
		}
	}
	return rows.Err()
}

// A repair searches sibling account homes. A duplicate candidate or an
// external locator cannot inherit ownership from the current provider.
func (p *businessProfile) privateCatalog(home string, catalog map[string]string) error {
	return p.database(filepath.Join(home, "state_5.sqlite"), func(ctx context.Context, tx *sql.Tx) error {
		for _, table := range []string{"threads", "thread_spawn_edges"} {
			if ok, e := plainTable(ctx, tx, table); e != nil || !ok {
				return unproven
			}
		}
		rows, e := tx.QueryContext(ctx, "SELECT id,rollout_path FROM threads")
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var id, path string
			if rows.Scan(&id, &path) != nil || catalog[id] != "" || !canonicalRollout(home, id, path) {
				return unproven
			}
			if _, ok := p.files[path]; !ok {
				return unproven
			}
			catalog[id] = path
		}
		if err := rows.Err(); err != nil {
			return err
		}
		var dangling bool
		err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM thread_spawn_edges e LEFT JOIN threads p ON p.id=e.parent_thread_id LEFT JOIN threads c ON c.id=e.child_thread_id WHERE p.id IS NULL OR c.id IS NULL OR c.id=p.id)").Scan(&dangling)
		if err != nil || dangling {
			return unproven
		}
		return nil
	})
}

func (p *businessProfile) history() error {
	var owner string
	var err error
	sessions, linked := map[string]string{}, map[string]bool{}
	for _, path := range p.listing[p.root] {
		name := filepath.Base(path)
		if name == "cindy.db"+migrationSuffix {
			if p.files[path], err = migrationEvidence(path); err != nil {
				return err
			}
			continue
		}
		base, role := sqliteMemberRole(name)
		if role != "database" {
			if _, found := p.files[filepath.Join(p.root, base)]; !found {
				return unproven
			}
			continue
		}
		if !cindyStoreName.MatchString(base) {
			continue
		}
		original, _, _ := strings.Cut(base, ".bak.")
		key := legacy.CindyOwnerDigest(original)
		if _, ok := p.files[filepath.Join(p.root, original)]; !ok || key == "" || owner != "" && key != owner {
			return unproven
		}
		owner = key
		if err = p.database(path, func(ctx context.Context, tx *sql.Tx) error { return localSessions(ctx, tx, sessions) }); err != nil {
			return err
		}
	}
	if owner == "" || len(sessions) == 0 {
		return unproven
	}
	account := filepath.Join(p.root, "codex-accounts", owner)
	locations := filepath.Join(account, "thread-index", "locations")
	if names := p.listing[filepath.Dir(account)]; len(names) != 1 || names[0] != account {
		return unproven
	}
	private := filepath.Join(p.root, "codex-home")
	homes := map[string]bool{private: true}
	for _, name := range p.listing[account] {
		if filepath.Base(name) != "thread-index" {
			homes[name] = true
		}
	}
	catalog := map[string]string{}
	for home := range homes {
		if err := p.privateCatalog(home, catalog); err != nil {
			return err
		}
	}
	for path := range p.files {
		if strings.HasSuffix(path, ".jsonl") && filepath.Base(path) != aggregateName {
			var meta doc
			proof, e := inspectedImage(path, p.layout.member(p.root, path), func(r io.Reader) error { return decodeHeader(r, &meta) })
			p.files[path] = proof
			if e != nil || catalog[str(meta["id"])] != path {
				return unproven
			}
		}
		if !strings.HasSuffix(path, ".json") || filepath.Base(path) == "auth.json" && homes[filepath.Dir(path)] {
			continue
		}
		if filepath.Dir(path) == p.root && strings.HasSuffix(path, migrationSuffix) {
			continue
		}
		id := strings.TrimSuffix(filepath.Base(path), ".json")
		if filepath.Dir(path) != locations || !IsThreadID(id) {
			return unproven
		}
		proof, raw, e := fileImage(path, 64<<10)
		if e != nil {
			return e
		}
		value, e := hostfs.DecodeJSON(raw)
		v, _ := value.(doc)
		home, rollout := str(v["sqliteHome"]), str(v["path"])
		if e != nil || len(v) != 3 || v["threadId"] != id || !homes[home] || !canonicalRollout(home, id, rollout) || hostfs.Local(rollout) != rollout {
			return unproven
		}
		// An intact stale locator can only resolve inside the pinned home.
		// A missing locator, in contrast, can invoke legacy preparation.
		provider, used := sessions[id]
		if provider != "" && home != filepath.Join(account, provider) || catalog[id] != rollout && (catalog[id] != "" || used) {
			return unproven
		}
		p.files[path] = proof
		linked[id] = true
	}
	for id := range sessions {
		if !linked[id] {
			return unproven
		}
	}
	return nil
}
