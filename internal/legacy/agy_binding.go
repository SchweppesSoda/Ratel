package legacy

import (
	"regexp"
	"sort"
)

var agyID = regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$")

// A native v1 AGY child has no storage_id. Its immutable evidence and single
// action must bind the same physical root, selected IDs and requested root IDs.
func agyStorageBinding(p doc, root, id string) bool {
	const family = "delete_antigravity_cli_sessions"
	if p["schema_version"] != "larj.child-operation-plan.v1" || p["document_type"] != "operation_plan" || p["writer"] != "antigravity-cli" || p["mutation_family"] != family {
		return false
	}
	ev, scope := obj(p["antigravity_cli_evidence"]), obj(p["scope"])
	if ev["schema_version"] != "lam.antigravity-cli-files.v1" || ev["root"] != root || scope["client"] != "antigravity" && scope["client"] != "cindy" {
		return false
	}
	if scope["client"] == "cindy" && len(list(p["cindy_sessions"])) == 0 {
		return false
	}
	a := list(p["actions"])
	if len(a) != 1 {
		return false
	}
	action := obj(a[0])
	if action["kind"] != family || action["action_id"] != family+":"+id {
		return false
	}
	stringsOf := func(v any) []string {
		xs := list(v)
		out := []string{}
		for _, u := range xs {
			s := text(u)
			if !agyID.MatchString(s) || len(out) > 0 && s <= out[len(out)-1] {
				return nil
			}
			out = append(out, s)
		}
		return out
	}
	requested, selected, affected := stringsOf(ev["requested_ids"]), stringsOf(ev["ids"]), stringsOf(action["affected_thread_ids"])
	if len(requested) == 0 || len(selected) == 0 || len(affected) != len(selected) || action["thread_id"] != requested[0] {
		return false
	}
	for i, x := range selected {
		if affected[i] != x {
			return false
		}
	}
	for _, x := range requested {
		i := sort.SearchStrings(selected, x)
		if i == len(selected) || selected[i] != x {
			return false
		}
	}
	if scope["client"] == "antigravity" {
		s := stringsOf(scope["record_ids"])
		if len(s) != len(requested) {
			return false
		}
		for i, v := range requested {
			if v != s[i] {
				return false
			}
		}
	}
	return true
}
