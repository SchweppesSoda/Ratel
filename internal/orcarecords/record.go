package orcarecords

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

var sessionID = regexp.MustCompile(`^[A-Za-z0-9_-]{8,128}$`)
var linkID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var namespace = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)
var homeVar = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
var profileID = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

const jsMin = -(1<<53 - 1)

func validText(v any, limit int) bool {
	s, ok := v.(string)
	if !ok || s == "" || len(s) > limit*4 {
		return false
	}
	n := 0
	for _, r := range s {
		if r < 32 || r == 127 {
			return false
		}
		n += utf16.RuneLen(r)
		if n > limit {
			return false
		}
	}
	return true
}
func member(v any, values ...string) bool {
	s, ok := v.(string)
	return ok && slices.Contains(values, s)
}
func present(m doc, k string) bool { _, ok := m[k]; return ok }
func num(v any, min int64) bool    { _, ok := integer(v, min); return ok }
func optionalText(m doc, k string, bound int) bool {
	return present(m, k) && (m[k] == nil || validText(m[k], bound))
}
func nullableChoice(m doc, k string, choices ...string) bool {
	return present(m, k) && (m[k] == nil || member(m[k], choices...))
}
func compact(v any) string { b, _ := legacy.CanonicalJSON(v); return string(b) }

type handle struct {
	id, provider, native, transport, origin, root, key, cursor string
	leaf                                                       any
	fence                                                      int64
}
type record struct {
	id, provider, host, wsl, home, launched string
	workspace, claudeLaunch                 string
	accountLocator                          doc
	handles                                 []handle
	recovery                                bool
}

func accountHome(raw any, provider string) (string, bool) {
	m, ok := raw.(doc)
	if !ok {
		return "", false
	}
	if present(m, "kind") {
		loc, _ := m["locator"].(doc)
		if provider == "codex" || provider == "claude" || m["kind"] != "opencode" || loc == nil {
			return "", false
		}
		return "", loc["kind"] == "unmanaged" || loc["kind"] == "managed" && profileID.MatchString(text(loc["managedProfileId"]))
	}
	v := text(m["variable"])
	return text(m["path"]), homeVar.MatchString(v) && validText(m["path"], 4096) && (provider != "codex" || v == "CODEX_HOME") && (provider != "claude" || v == "CLAUDE_CONFIG_DIR")
}
func parseHandle(raw any) (handle, string) {
	link, ok := raw.(doc)
	h, _ := link["handle"].(doc)
	if !ok || h == nil {
		return handle{}, "provider_handle_invalid"
	}
	out := handle{id: text(link["linkId"]), origin: text(link["origin"])}
	ns := ""
	if present(h, "provider") {
		out.provider = text(h["provider"])
		if !member(out.provider, "codex", "claude") || present(h, "agent") || present(h, "transport") || present(h, "nativeId") || present(h, "resumeCursor") {
			return out, "provider_handle_invalid"
		}
		ns = out.provider
		out.transport = "codex-app-server"
		out.native = text(h["threadId"])
		if out.provider == "claude" {
			out.transport = "claude-sdk"
			out.native = text(h["sessionId"])
			out.leaf = h["leafUuid"]
			if !present(h, "leafUuid") || out.leaf != nil && (!validText(out.leaf, 512) || strings.TrimSpace(text(out.leaf)) != text(out.leaf)) {
				return out, "provider_handle_invalid"
			}
			out.cursor = text(out.leaf)
		}
	} else {
		out.provider = text(h["agent"])
		out.transport = text(h["transport"])
		out.native = text(h["nativeId"])
		if !namespace.MatchString(out.provider) || !namespace.MatchString(out.transport) || member(out.provider, "codex", "claude") {
			return out, "provider_handle_invalid"
		}
		if present(h, "resumeCursor") {
			s, ok := h["resumeCursor"].(string)
			if !ok || s == "" || len(utf16.Encode([]rune(s))) > 4096 {
				return out, "provider_handle_invalid"
			}
			out.cursor = s
		}
		ns = out.transport + "/" + out.provider
	}
	if !validText(out.native, 512) || strings.TrimSpace(out.native) != out.native {
		return out, "provider_handle_invalid"
	}
	if !linkID.MatchString(out.id) || !member(out.origin, "created", "adopted", "resumed", "forked") || !num(link["mintedAtFence"], 0) || !num(link["observedAt"], jsMin) {
		return out, "provider_link_invalid"
	}
	out.fence, _ = integer(link["mintedAtFence"], 0)
	out.root = ns + ":" + compact(out.native)
	out.key = out.root
	if out.provider == "claude" {
		out.key = "claude:" + compact([]any{out.native, out.leaf})
	}
	return out, ""
}
func handles(v any, provider string) ([]handle, bool, string) {
	links, ok := v.([]any)
	if !ok || len(links) > 256 {
		return nil, false, "provider_chain_invalid"
	}
	observed := map[string]bool{}
	out := []handle{}
	prev := handle{fence: -1}
	recover := false
	limit := 512
	if provider != "codex" && provider != "claude" {
		limit = 8192
	}
	for i, raw := range links {
		h, c := parseHandle(raw)
		if c != "" {
			return nil, false, c
		}
		link := raw.(doc)
		if h.provider != provider || observed[h.id] || h.fence < prev.fence || i > 0 && h.transport != prev.transport {
			return nil, false, "provider_chain_invalid"
		}
		switch {
		case present(link, "replaces"):
			r, _ := link["replaces"].(doc)
			if i == 0 || limit != 8192 || h.origin != "created" || h.root == prev.root || r == nil || r["key"] != prev.key || !validText(r["reason"], 64) || !num(r["replacedAt"], 0) {
				return nil, false, "provider_chain_invalid"
			}
			recover = true
		case i == 0:
			if h.origin != "created" && h.origin != "adopted" {
				return nil, false, "provider_chain_invalid"
			}
		case h.origin == "resumed":
			if h.root != prev.root || h.cursor == prev.cursor && h.fence == prev.fence {
				return nil, false, "provider_chain_resume_invalid"
			}
		case h.origin == "forked":
			k := text(link["forkedFromKey"])
			if h.root == prev.root || !validText(k, limit) || k != strings.TrimSpace(k) || k != prev.key {
				return nil, false, "provider_chain_fork_invalid"
			}
		default:
			return nil, false, "provider_chain_invalid"
		}
		if h.origin != "forked" && present(link, "forkedFromKey") || present(link, "supersedesKey") && (h.origin != "created" || !validText(link["supersedesKey"], limit)) {
			return nil, false, "provider_chain_invalid"
		}
		recover = recover || present(link, "supersedesKey")
		out = append(out, h)
		observed[h.id] = true
		prev = h
	}
	return out, recover, ""
}
func leaseCode(m doc, id string, hs []handle) string {
	if m == nil || m["sessionId"] != id || !member(m["runtimeKind"], "native", "tui") || !num(m["runtimeFence"], 0) || !nullableChoice(m, "handoffStage", "preparing", "old-owner-stopped", "new-owner-proving", "recovering", "manual-recovery") || !optionalText(m, "provenHandleLinkId", 128) || !optionalText(m, "reservedSpawnToken", 512) || !optionalText(m, "handoffOperationId", 512) {
		return "record_lease_invalid"
	}
	_, unreconciled := m["unreconciled"].(bool)
	if !num(m["leaseDeadlineAt"], jsMin) || !num(m["lastRenewedAt"], jsMin) || !validText(m["claimKeyId"], 512) || !member(m["claimStatus"], "reserved", "live", "conflicted", "released") || !unreconciled {
		return "record_lease_invalid"
	}
	if !present(m, "ownerProcess") {
		return "record_owner_invalid"
	}
	if x := m["ownerProcess"]; x != nil {
		obj, _ := x.(doc)
		if obj == nil || !validText(obj["hostId"], 512) || !num(obj["pid"], 1) || !present(obj, "processStartTimeMs") || obj["processStartTimeMs"] != nil && !num(obj["processStartTimeMs"], 0) || !validText(obj["spawnToken"], 512) {
			return "record_owner_invalid"
		}
	}
	if x := m["journalCheckpoint"]; x != nil {
		cp, _ := x.(doc)
		if cp == nil || !num(cp["epoch"], 0) || !num(cp["sequence"], 0) {
			return "record_lease_invalid"
		}
	}
	if !present(m, "deathEvidence") {
		return "record_lease_invalid"
	}
	if x := m["deathEvidence"]; x != nil {
		d, _ := x.(doc)
		at, ok := integer(d["observedAt"], 0)
		if d == nil || !ok || !member(d["kind"], "exit-observed", "kill-delivered", "pid-absent", "identity-mismatch") || !validText(d["detail"], 512) || present(d, "ownerFence") && !num(d["ownerFence"], 0) {
			return "record_lease_invalid"
		}
		if present(d, "lastProvenAliveAt") {
			alive, ok := integer(d["lastProvenAliveAt"], 0)
			if !ok || alive > at {
				return "record_lease_invalid"
			}
		}
	}
	if m["claimStatus"] == "live" {
		f, _ := integer(m["runtimeFence"], 0)
		if m["ownerProcess"] == nil || m["provenHandleLinkId"] != nil && (len(hs) == 0 || m["provenHandleLinkId"] != hs[len(hs)-1].id || f != hs[len(hs)-1].fence) {
			return "record_live_lease_invalid"
		}
	}
	return ""
}
func ancillary(m doc) string {
	if !num(m["createdAt"], jsMin) || !num(m["updatedAt"], jsMin) || present(m, "launchEnv") {
		return "record_shape_invalid"
	}
	if present(m, "options") {
		x, ok := m["options"].(doc)
		if !ok || len(x) > 32 {
			return "record_options_invalid"
		}
		for k, v := range x {
			if !validText(k, 512) || !validText(v, 512) {
				return "record_options_invalid"
			}
		}
	}
	if present(m, "conversationName") {
		s := text(m["conversationName"])
		if !validText(s, 200) || s != strings.Join(strings.Fields(s), " ") || strings.Trim(s, " \u200c\u200d") == "" || strings.IndexFunc(s, func(r rune) bool {
			return r != '\u200c' && r != '\u200d' && (unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp, unicode.Cf))
		}) >= 0 {
			return "record_conversation_name_invalid"
		}
	}
	if present(m, "launchArgs") {
		a, ok := m["launchArgs"].([]any)
		if !ok || len(a) > 256 {
			return "record_launch_args_invalid"
		}
		for _, v := range a {
			s, ok := v.(string)
			if !ok || strings.ContainsRune(s, 0) {
				return "record_launch_args_invalid"
			}
		}
		if len(compact(a)) > 16384 {
			return "record_launch_args_invalid"
		}
	}
	return ""
}
func parseRecord(rowID string, v any) (record, string) {
	m, ok := v.(doc)
	if !ok || !num(m["schemaVersion"], 0) || textOfNum(m["schemaVersion"]) != "2" {
		return record{}, "record_schema_unsupported"
	}
	r := record{id: text(m["sessionId"]), provider: text(m["provider"])}
	if !sessionID.MatchString(r.id) || r.id != rowID {
		return r, "record_identity_invalid"
	}
	loc, _ := m["location"].(doc)
	if loc == nil || !validText(loc["executionHostId"], 512) || !present(loc, "wslDistro") || loc["wslDistro"] != nil && !validText(loc["wslDistro"], 512) || !validText(loc["workspaceId"], 512) || !member(loc["workspaceKind"], "folder", "git-worktree") {
		return r, "record_location_invalid"
	}
	r.workspace = text(loc["workspaceId"])
	r.host = text(loc["executionHostId"])
	r.wsl = text(loc["wslDistro"])
	if !namespace.MatchString(r.provider) {
		return r, "record_provider_unsupported"
	}
	r.home, ok = accountHome(m["accountHome"], r.provider)
	if !ok {
		return r, "record_account_home_invalid"
	}
	r.accountLocator = remoteAccountLocator(m["accountHome"].(doc))
	var c string
	r.handles, r.recovery, c = handles(m["providerHandleChain"], r.provider)
	if c != "" {
		return r, c
	}
	lease, _ := m["lease"].(doc)
	if c = leaseCode(lease, r.id, r.handles); c != "" {
		return r, c
	}
	if c = ancillary(m); c != "" {
		return r, c
	}
	r.recovery = r.recovery || lease["runtimeKind"] != "native" || member(lease["handoffStage"], "preparing", "old-owner-stopped", "manual-recovery") || present(m, "rewind") || present(m, "conversationCommand")
	if r.provider == "codex" && present(m, "launchedAccount") {
		launched, _ := m["launchedAccount"].(doc)
		f, b := integer(launched["fence"], 1)
		actual, valid := accountHome(launched["accountHome"], r.provider)
		if launched == nil || !b || !valid {
			return r, "record_account_home_invalid"
		}
		leaseFence, _ := integer(lease["runtimeFence"], 0)
		r.launched = actual
		r.recovery = r.recovery || actual != r.home || f > leaseFence
	} else if r.provider == "claude" && present(m, "launchedAccount") {
		r.claudeLaunch = claudeLaunchHome(m, loc, lease, r.handles)
		r.recovery = r.recovery || r.claudeLaunch == "" || r.claudeLaunch != r.home || present(m, "forkedFrom") || present(m, "providerContextBoundary")
	}
	return r, ""
}
func textOfNum(v any) string {
	if n, ok := v.(interface{ String() string }); ok {
		return n.String()
	}
	return ""
}
