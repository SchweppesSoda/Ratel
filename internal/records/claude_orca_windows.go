package records

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"

	"github.com/SchweppesSoda/Ratel/internal/hostfs"
)

// An Orca cursor approves one linear transcript ending at that leaf.
// Compare its bytes to the frozen manifest, including the trailing newline.
func orcaClaudeCursor(front, payload doc) error {
	invalid := errors.New("Orca cursor does not own the entire Claude transcript")
	nodes := objectValues(payload["manifest"])
	cursors := stringValues(front["cursors"])
	paths := stringValues(payload["transcript_paths"])
	if len(nodes) != 1 || len(paths) != 1 || len(cursors) == 0 || norm(paths[0]) != nodes[0]["path"] {
		return invalid
	}
	info, ok, err := observe(paths[0], "file")
	if err != nil || !ok {
		return invalid
	}
	data, err := hostfs.ReadMetadata(paths[0], info, 16<<20)
	if err != nil || !bytes.HasSuffix(data, []byte("\n")) || checksumText(string(data)) != nodes[0]["sha256"] {
		return invalid
	}
	return checkOrcaChain(data, stringAt(payload, "session_id"), stringAt(front, "launch_directory"), cursors)
}

func checkOrcaChain(data []byte, id, cwd string, cursors []string) error {
	invalid := errors.New("invalid or branched Orca Claude history")
	order := map[string]int{}
	var last any
	var metadata []string
	for line := range bytes.Lines(data) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		v, e := hostfs.DecodeJSON(line)
		row := asObject(v)
		if e != nil || row == nil || row["isSidechain"] != nil && row["isSidechain"] != false || row["parent_tool_use_id"] != nil ||
			row["sessionId"] != nil && row["sessionId"] != id || cwd != "" && row["cwd"] != nil && row["cwd"] != cwd {
			return invalid
		}
		kind := stringAt(row, "type")
		if row["uuid"] == nil {
			switch {
			case kind == "file-history-snapshot" && stringAt(row, "messageId") != "" && asObject(row["snapshot"])["messageId"] == stringAt(row, "messageId"):
				metadata = append(metadata, stringAt(row, "messageId"))
			case kind == "last-prompt" && row["sessionId"] == id:
				metadata = append(metadata, stringAt(row, "leafUuid"))
			case kind == "agent-name" && row["sessionId"] == id:
			case last != nil && row["sessionId"] == id && claudeResumeMetadata(kind, row):
			default:
				return invalid
			}
			continue
		}
		uid := stringAt(row, "uuid")
		parent := row["parentUuid"]
		if _, ok := parent.(string); !ok {
			parent = row["logicalParentUuid"]
		}
		if uid == "" || order[uid] != 0 || row["sessionId"] != id || parent != last ||
			!slices.Contains([]string{"user", "assistant", "system", "attachment"}, kind) || last == nil && kind != "user" {
			return invalid
		}
		order[uid] = len(order) + 1
		last = uid
	}
	if len(cursors) == 0 || last != cursors[len(cursors)-1] {
		return invalid
	}
	for _, c := range metadata {
		if order[c] == 0 {
			return invalid
		}
	}
	prev := 0
	for _, c := range cursors {
		if order[c] == 0 || order[c] < prev {
			return invalid
		}
		prev = order[c]
	}
	return nil
}

// Claude Code 2.1.337 appends these session-level bookkeeping rows even
// on an offline, empty-input resume. A row with a message, parent, cursor
// or unrecognised payload must not be treated as bookkeeping.
func claudeResumeMetadata(kind string, row doc) bool {
	switch kind {
	case "atis-latch", "mode":
		key := "atis"
		if kind == "mode" {
			key = "mode"
		}
		_, ok := row[key].(string)
		return len(row) == 3 && ok
	case "api-request-route":
		_, p := row["provider"].(string)
		_, c := row["credential"].(string)
		return len(row) == 4 && p && c
	case "cost-state":
		if len(row) != 12 {
			return false
		}
		for _, key := range []string{"totalCostUSD", "totalAPIDuration", "totalAPIDurationWithoutRetries", "totalToolDuration", "totalLinesAdded", "totalLinesRemoved", "totalDuration", "startTime"} {
			if _, ok := row[key].(json.Number); !ok {
				return false
			}
		}
		_, flag := row["hasUnknownModelCost"].(bool)
		return flag && asObject(row["modelUsage"]) != nil
	}
	return false
}
