package paseo

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

var conversationID = regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$")

func pluginSession(value any) string {
	v, _ := value.(Doc)
	data, _ := v["data"].(Doc)
	if len(v) != 2 || v["version"] != json.Number("1") || len(data) != 1 {
		return ""
	}
	for _, name := range []string{"sessionId", "conversationId"} {
		if id := stringOf(data[name]); conversationID.MatchString(id) {
			return id
		}
	}
	return ""
}

func pluginHandle(value any) string {
	s := stringOf(value)
	if !strings.HasPrefix(s, "plugin:") || utf8.RuneCountInString(s) > 4096 {
		return ""
	}
	decoded, err := hostfs.DecodeJSON([]byte(s[len("plugin:"):]))
	if err != nil {
		return ""
	}
	return pluginSession(decoded)
}

func onlyKeys(value Doc, names ...string) bool {
	for k := range value {
		if !slices.Contains(names, k) {
			return false
		}
	}
	return true
}

// Decode only the built-in plugin envelope. A raw UUID or an inconsistent
// second resume handle must not become a native reference.
func antigravityReferences(v Doc) []Handle {
	persistence, _ := v["persistence"].(Doc)
	sid := pluginHandle(persistence["sessionId"])
	if sid == "" || persistence["provider"] != "antigravity" || !onlyKeys(persistence, "provider", "sessionId", "metadata") {
		return nil
	}
	refs := []Handle{{"antigravity", sid, "id", "persistence/sessionId"}}
	if persistence["metadata"] != nil {
		m, _ := persistence["metadata"].(Doc)
		if pluginSession(m["pluginProviderPersistence"]) != sid || !onlyKeys(m, "pluginProviderPersistence", "cwd", "mcpServers") {
			return nil
		}
		if servers, exists := m["mcpServers"]; exists {
			if _, ok := servers.(Doc); !ok {
				return nil
			}
		}
		if raw, exists := m["cwd"]; exists {
			left, right := hostfs.Local(stringOf(raw)), hostfs.Local(stringOf(v["cwd"]))
			if left == "" || right == "" {
				return nil
			}
			if left != right {
				a, ae := os.Stat(left)
				b, be := os.Stat(right)
				if ae != nil || be != nil || !os.SameFile(a, b) {
					return nil
				}
			}
		}
		refs = append(refs, Handle{"antigravity", sid, "id", "persistence/metadata/pluginProviderPersistence"})
	}
	if v["runtimeInfo"] != nil {
		runtime, _ := v["runtimeInfo"].(Doc)
		if runtime["provider"] != "antigravity" || !onlyKeys(runtime, "provider", "sessionId", "model", "thinkingOptionId", "modeId") {
			return nil
		}
		if runtime["sessionId"] != nil {
			if pluginHandle(runtime["sessionId"]) != sid {
				return nil
			}
			refs = append(refs, Handle{"antigravity", sid, "id", "runtimeInfo/sessionId"})
		}
	}
	return refs
}
