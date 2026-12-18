package maintenance

import (
	"testing"

	"github.com/SchweppesSoda/Ratel/internal/legacy"
)

func TestBundleCommitRequiresOriginalAction(t *testing.T) {
	o := operation{action: "selected"}
	j := legacy.BatchJournal{State: object{"mutation_started": true, "modified": true}}
	j.Events = []object{
		{"action_id": "selected", "event": "mutation_started", "modified": false},
		{"action_id": "other", "event": "mutation_observed", "modified": true},
	}
	if j.MutationObserved(o.action) {
		t.Fatal("a directory timestamp or another action cannot prove disposal")
	}
	j.Events = append(j.Events, object{"action_id": "selected", "event": "mutation_observed", "modified": true})
	if !j.MutationObserved(o.action) {
		t.Fatal("missing commit observation")
	}
}
