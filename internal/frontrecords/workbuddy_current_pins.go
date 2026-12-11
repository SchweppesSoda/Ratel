package frontrecords

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
)

// The vendor's JSONL recovery uses fs.stat().mtimeMs/birthtimeMs verbatim.
// SQLite may retain a fractional millisecond even in an INTEGER-affinity column.
func (s *buddyData) currentFileClock(key string, value any) bool {
	stamp, ok := value.(float64)
	return s.layout.display != "" && ok && slices.Contains([]string{"created_at", "updated_at", "last_activity_at"}, key) && !math.IsNaN(stamp) && stamp >= 0 && stamp <= 8640000000000000
}

func (s *buddyData) currentPins(obj doc, src string, scope buddyRef) error {
	if len(obj) == 0 || !buddyAllowed(obj, []string{"pinned", "pinnedLayout"}) {
		return errors.New("workbuddy_ui_schema_unknown")
	}
	for _, key := range []string{"pinned", "pinnedLayout"} {
		value, exists := obj[key]
		if !exists {
			continue
		}
		entries, ok := value.([]any)
		if !ok {
			return errors.New("workbuddy_ui_schema_unknown")
		}
		if len(entries) > 20000 {
			return errors.New("workbuddy_discovery_limit_exceeded")
		}
		for n, entry := range entries {
			item, ok := entry.(doc)
			if !ok {
				return errors.New("workbuddy_ui_schema_unknown")
			}
			id, ok := item["id"].(string)
			if !ok || id == "" || !buddyText(id) {
				return errors.New("workbuddy_ui_schema_unknown")
			}
			role := "pinned"
			if key == "pinnedLayout" {
				if len(item) != 2 || !buddyAllowed(item, []string{"id", "kind"}) {
					return errors.New("workbuddy_ui_schema_unknown")
				}
				switch item["kind"] {
				case "space":
					continue
				case "conversation":
					role = "pinned_layout"
				default:
					return errors.New("workbuddy_ui_schema_unknown")
				}
			} else {
				if !buddyAllowed(item, []string{"id", "groupKey", "pinnedAt"}) {
					return errors.New("workbuddy_ui_schema_unknown")
				}
				if v, ok := item["groupKey"]; ok && !buddyText(v) {
					return errors.New("workbuddy_ui_metadata_unknown")
				}
				if v, ok := item["pinnedAt"]; ok {
					stamp, ok := v.(json.Number)
					if !ok {
						return errors.New("workbuddy_ui_metadata_unknown")
					}
					ms, err := stamp.Float64()
					if err != nil || ms < 0 || ms > 8640000000000000 {
						return errors.New("workbuddy_ui_metadata_unknown")
					}
				}
			}
			if !buddyUUID.MatchString(id) {
				return errors.New("workbuddy_ui_schema_unknown")
			}
			s.addRef(id, src, role, n, item, scope)
		}
	}
	return nil
}
