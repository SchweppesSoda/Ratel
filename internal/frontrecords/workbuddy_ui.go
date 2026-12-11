package frontrecords

import (
	"encoding/json"
	"errors"
	"github.com/SchweppesSoda/Ratel/internal/hostfs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var buddyUserScope = regexp.MustCompile("^user-([0-9a-f-]{36})(?:-([A-Za-z0-9_-]+))?$")

type buddySource struct {
	role  string
	scope buddyRef
}

func buddyAllowed(m doc, keys []string) bool {
	for key := range m {
		if !slices.Contains(keys, key) {
			return false
		}
	}
	return true
}
func buddyUIValue(v any) bool {
	switch val := v.(type) {
	case string:
		return true
	case json.Number:
		_, e := val.Int64()
		return e == nil
	default:
		return false
	}
}
func (s *buddyData) readUI(rootEntries []string) error {
	sources := map[string]buddySource{}
	users := map[string]bool{}
	for _, r := range s.sessions {
		if r.row != nil && buddyUUID.MatchString(text(r.row["user_id"])) {
			users[text(r.row["user_id"])] = true
		}
	}
	for _, p := range rootEntries {
		if name := filepath.Base(p); buddyUUID.MatchString(name) {
			if _, e := s.files.observe(p, "dir", false); e != nil {
				return e
			}
			users[name] = true
		}
	}
	for user := range users {
		sources[filepath.Join(s.root, user, "sidebar-list-snapshot.json")] = buddySource{role: "sidebar"}
	}
	dirs, e := s.files.children(filepath.Join(s.root, "storage"), true)
	if e != nil {
		return e
	}
	for _, dir := range dirs {
		m := buddyUserScope.FindStringSubmatch(filepath.Base(dir))
		if m == nil || !buddyUUID.MatchString(m[1]) {
			continue
		}
		if _, e := s.files.observe(dir, "dir", false); e != nil {
			return e
		}
		ref := buddyRef{user: m[1], env: m[2]}
		sources[filepath.Join(dir, "conversations.json")] = buddySource{"pinned", ref}
		glob := filepath.Join(dir, "global")
		v, e := s.files.observe(glob, "dir", true)
		if e != nil {
			return e
		}
		if v != nil {
			ref.current = true
			sources[filepath.Join(glob, "conversations.json")] = buddySource{"pinned", ref}
		}
	}
	for _, src := range sorted(sources) {
		raw, e := s.files.raw(src)
		if e != nil {
			return e
		}
		if raw == nil {
			continue
		}
		value, e := hostfs.DecodeJSON(raw)
		if e != nil {
			if e.Error() == "duplicate key" {
				return errors.New("workbuddy_json_duplicate_key")
			}
			return errors.New("workbuddy_ui_unreadable")
		}
		d, ok := value.(doc)
		if !ok {
			return errors.New("workbuddy_ui_schema_unknown")
		}
		sg := sources[src]
		if s.layout.display != "" && sg.role == "pinned" {
			if e := s.currentPins(d, src, sg.scope); e != nil {
				return e
			}
			continue
		}
		key := "pinned"
		if sg.role == "sidebar" {
			if len(d) != 3 || d["version"] != json.Number("1") || !buddyUIValue(d["savedAt"]) {
				return errors.New("workbuddy_ui_schema_unknown")
			}
			key = "items"
		} else if len(d) != 1 {
			return errors.New("workbuddy_ui_schema_unknown")
		}
		rows, ok := d[key].([]any)
		if !ok {
			return errors.New("workbuddy_ui_schema_unknown")
		}
		if len(rows) > 20000 {
			return errors.New("workbuddy_discovery_limit_exceeded")
		}
		for n, val := range rows {
			m, ok := val.(doc)
			if !ok || !buddyUUID.MatchString(text(m["id"])) {
				return errors.New("workbuddy_ui_schema_unknown")
			}
			if sg.role == "pinned" {
				if len(m) != 2 {
					return errors.New("workbuddy_ui_schema_unknown")
				}
				if _, ok := m["groupKey"].(string); !ok {
					return errors.New("workbuddy_ui_schema_unknown")
				}
			} else {
				if !buddyAllowed(m, strings.Fields("id title state transport kind lastActivityAt isPinned conversationOrigin updatedAt isUserDefinedTitle space")) {
					return errors.New("workbuddy_ui_schema_unknown")
				}
				for _, k := range []string{"state", "transport", "kind", "conversationOrigin"} {
					if m[k] != nil {
						if _, ok := m[k].(string); !ok {
							return errors.New("workbuddy_ui_metadata_unknown")
						}
					}
				}
				for _, k := range []string{"lastActivityAt", "updatedAt"} {
					if m[k] != nil && !buddyUIValue(m[k]) {
						return errors.New("workbuddy_ui_metadata_unknown")
					}
				}
				if m["space"] != nil {
					space, ok := m["space"].(doc)
					if !ok || !buddyAllowed(space, []string{"type", "name"}) {
						return errors.New("workbuddy_ui_schema_unknown")
					}
				}
			}
			s.addRef(text(m["id"]), src, sg.role, n, m, sg.scope)
		}
	}
	return nil
}
