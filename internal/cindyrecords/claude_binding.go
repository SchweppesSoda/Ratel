package cindyrecords

import "github.com/SchweppesSoda/Ratel/internal/records"

func explicitClaude(o options) bool {
	return len(o["engine"]) == 1 && last(o, "engine") == "claude" && len(o["cindy_root"]) == 1 && len(o["cindy_db"]) == 1 && len(o["claude_config_dir"]) == 1 && len(o["cindy_codex_home"]) == 0
}

func cindyClaudeRows(n namespace) (map[string]doc, error) {
	rows, e := records.ClaudeBindingRows(n.home)
	if e != nil {
		return nil, e
	}
	out := map[string]doc{}
	for _, row := range rows {
		out[str(row["session_id"])] = row
	}
	return out, nil
}
