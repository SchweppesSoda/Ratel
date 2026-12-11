package orcarecords

import (
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// RemoteRecords projects only validated journal metadata. A provider home is a
// locator recorded by the product and is never opened by this operation.
func RemoteRecords(root string) ([]map[string]any, error) {
	j := readJournal(root, journalPath(root))
	if len(j.errors) != 0 {
		return nil, errors.New("orca_journal_inventory_incomplete")
	}
	rows := make([]doc, 0, len(j.records))
	for _, r := range j.records {
		var transport any
		ids := make([]string, 0, len(r.handles))
		for _, h := range r.handles {
			transport = h.transport
			ids = append(ids, h.native)
		}
		row := doc{
			"record_id": r.id, "engine": r.provider, "execution_host": r.host,
			"execution_route": remoteRoute(r.host, r.wsl), "workspace_id": r.workspace,
			"wsl_distro": nullText(r.wsl), "provider_transport": transport,
			"provider_home": nullText(r.home), "native_ids": ids,
		}
		if r.accountLocator != nil {
			row["account_locator"] = r.accountLocator
		}
		if r.provider == "claude" {
			leaves := make([]any, 0, len(r.handles))
			for _, h := range r.handles {
				leaves = append(leaves, h.leaf)
			}
			row["leaf_uuids"] = leaves
			row["launched_home"] = nullText(r.claudeLaunch)
		} else if r.launched != "" {
			row["launched_home"] = r.launched
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func nullText(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func remoteRoute(host, wsl string) string {
	if host == "local" {
		if wsl != "" {
			return "wsl"
		}
		return "local"
	}
	kind, encoded, _ := strings.Cut(host, ":")
	if (kind == "ssh" || kind == "runtime") && encoded != "" && !strings.Contains(encoded, "|") {
		id, err := url.PathUnescape(encoded)
		if err == nil && utf8.ValidString(id) {
			return kind
		}
	}
	return "unknown"
}

// accountHome validated these fields before projecting them. Unknown product
// fields in locator, launch recipes and leases may contain private material.
func remoteAccountLocator(home doc) doc {
	loc, _ := home["locator"].(doc)
	if home["kind"] != "opencode" || loc == nil {
		return nil
	}
	out := doc{"kind": loc["kind"]}
	if loc["kind"] == "managed" {
		out["managedProfileId"] = loc["managedProfileId"]
	}
	return out
}

var managedAccount = regexp.MustCompile(`^[A-Za-z0-9_-]{1,512}$`)

func claudeLaunchHome(m, loc, lease doc, hs []handle) string {
	if len(hs) == 0 {
		return ""
	}
	launch, _ := m["launchedAccount"].(doc)
	home, _ := launch["accountHome"].(doc)
	path, valid := accountHome(home, "claude")
	fence, ok := integer(launch["fence"], 1)
	current, _ := integer(lease["runtimeFence"], 0)
	if !valid || !ok || fence > current || fence != hs[len(hs)-1].fence {
		return ""
	}
	if !present(m, "acquiredAccount") {
		return path
	}
	receipt, _ := m["acquiredAccount"].(doc)
	for _, key := range []string{"version", "hostId", "sessionId", "scope", "context", "fence", "observedThroughFence", "generation", "spawnToken", "recipe"} {
		if len(receipt) != 10 || !present(receipt, key) {
			return ""
		}
	}
	host := text(receipt["hostId"])
	scope := host + "\x00" + text(loc["wslDistro"]) + "\x00" + text(loc["workspaceId"])
	version, _ := integer(receipt["version"], 1)
	captured, hasFence := integer(receipt["fence"], 1)
	observed, hasCurrent := integer(receipt["observedThroughFence"], 0)
	boundary, validBoundary := m["providerContextBoundary"].(doc)
	// A missing, null or empty boundary represents the default operation.
	if !validBoundary && !emptyJSON(m["providerContextBoundary"]) {
		return ""
	}
	if version != 1 || !shortString(host, 512) || !shortString(receipt["generation"], 512) || !shortString(receipt["spawnToken"], 512) ||
		(host != "local" && host != text(loc["executionHostId"])) || receipt["scope"] != scope || receipt["sessionId"] != text(m["sessionId"]) ||
		!hasFence || captured != fence || !hasCurrent || observed != current || !reflect.DeepEqual(receipt["context"], boundary["operationId"]) {
		return ""
	}
	recipe, _ := receipt["recipe"].(doc)
	if len(recipe) != 3 || recipe["home"] != path {
		return ""
	}
	switch recipe["route"] {
	case "system":
		if present(recipe, "configDir") && (recipe["configDir"] == nil || recipe["configDir"] == path) {
			return path
		}
	case "managed":
		if managedAccount.MatchString(text(recipe["accountId"])) {
			return path
		}
	}
	return ""
}

func emptyJSON(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case bool:
		return !t
	case string:
		return t == ""
	case []any:
		return len(t) == 0
	case json.Number:
		n, err := t.Float64()
		return err == nil && n == 0
	}
	return false
}

func shortString(v any, max int) bool {
	s, ok := v.(string)
	return ok && s != "" && utf8.RuneCountInString(s) <= max
}

var startTicks = regexp.MustCompile(`^[0-9]{1,32}$`)
var isoWeek = regexp.MustCompile(`^([0-9]{4})(?:-W([0-9]{2})(?:-([1-7]))?|W([0-9]{2})([1-7])?)$`)
var isoClock = regexp.MustCompile(`^(?:[0-9]{2}(?::[0-9]{2}(?::[0-9]{2})?)?|[0-9]{4}(?:[0-9]{2})?)(?:[.,][0-9]+)?$`)

// The old lock reader accepts timezone-aware datetime.fromisoformat values
// with a literal T, including basic dates, week dates and numeric offsets.
func lockDate(s string) bool {
	for _, layout := range []string{"2006-01-02", "20060102"} {
		if date, err := time.Parse(layout, s); err == nil && date.Year() >= 1 {
			return true
		}
	}
	m := isoWeek.FindStringSubmatch(s)
	if m == nil {
		return false
	}
	year, _ := strconv.Atoi(m[1])
	week, _ := strconv.Atoi(m[2] + m[4])
	day, _ := strconv.Atoi(m[3] + m[5])
	if day == 0 {
		day = 1
	}
	_, maxWeek := time.Date(year, 12, 28, 0, 0, 0, 0, time.UTC).ISOWeek()
	if year < 1 || week < 1 || week > maxWeek {
		return false
	}
	jan4 := time.Date(year, 1, 4, 0, 0, 0, 0, time.UTC)
	monday := jan4.AddDate(0, 0, -(int(jan4.Weekday())+6)%7)
	return monday.AddDate(0, 0, (week-1)*7+day-1).Year() <= 9999
}

func lockTimePart(s string, offset bool) bool {
	if !isoClock.MatchString(s) {
		return false
	}
	if i := strings.IndexAny(s, ".,"); i >= 0 {
		s = s[:i]
	}
	digits := strings.ReplaceAll(s, ":", "") + "0000"
	h, _ := strconv.Atoi(digits[:2])
	m, _ := strconv.Atoi(digits[2:4])
	sec, _ := strconv.Atoi(digits[4:6])
	if offset {
		return h*3600+m*60+sec < 24*3600
	}
	return h < 24 && m < 60 && sec < 60
}

func lockTimestamp(s string) bool {
	date, tod, found := strings.Cut(s, "T")
	if !found || !lockDate(date) {
		return false
	}
	if t, utc := strings.CutSuffix(tod, "Z"); utc {
		return lockTimePart(t, false)
	}
	i := strings.IndexAny(tod, "+-")
	return i > 0 && lockTimePart(tod[:i], false) && lockTimePart(tod[i+1:], true)
}

func boundedLockJSON(v any, depth int) bool {
	if depth > 64 {
		return false
	}
	// The 64 KiB file limit implies fewer than 100,000 JSON nodes.
	switch v := v.(type) {
	case doc:
		for _, item := range v {
			if !boundedLockJSON(item, depth+1) {
				return false
			}
		}
	case []any:
		for _, item := range v {
			if !boundedLockJSON(item, depth+1) {
				return false
			}
		}
	}
	return true
}

func validRuntimeLock(lock doc) bool {
	if !num(lock["pid"], 1) || !present(lock, "startedAtMs") || !shortString(lock["identity"], 1024) ||
		!shortString(lock["version"], 255) || !shortString(lock["nonce"], 255) || !shortString(lock["acquiredAt"], 4096) ||
		present(lock, "role") && !member(lock["role"], "desktop", "orcad") ||
		present(lock, "linuxStartTicks") && !startTicks.MatchString(text(lock["linuxStartTicks"])) {
		return false
	}
	for _, k := range []string{"machineIdentity", "host", "bootId"} {
		if present(lock, k) && !shortString(lock[k], 255) {
			return false
		}
	}
	if start := lock["startedAtMs"]; start != nil {
		n, ok := start.(json.Number)
		if !ok {
			return false
		}
		f, err := n.Float64()
		if err != nil || f < 0 {
			return false
		}
	}
	return lockTimestamp(text(lock["acquiredAt"])) && boundedLockJSON(lock, 0)
}

// RuntimeObservation reports the published lock's role/version. The lock is
// metadata, not evidence of process liveness or an authorization to write.
func RuntimeObservation(root string) map[string]any {
	out := doc{"lock_state": "unverified", "role": nil, "version": nil}
	path := filepath.Join(root, "orcad.lock")
	v := hostfs.NewProbe().Inspect(path, "orca", "file")
	if v.Status == "missing" {
		out["lock_state"] = "absent"
		return out
	}
	if v.Info == nil {
		return out
	}
	raw, err := hostfs.ReadMetadata(path, v.Info, 64<<10)
	if err != nil {
		return out
	}
	value, err := hostfs.DecodeJSON(raw)
	lock, _ := value.(doc)
	if err == nil && validRuntimeLock(lock) {
		out["lock_state"], out["role"], out["version"] = "recorded", lock["role"], lock["version"]
	}
	return out
}
