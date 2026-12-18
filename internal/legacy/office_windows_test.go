package legacy

import "testing"

func TestOfficePredecessorRequiresItsSingleFrozenAction(t *testing.T) {
	action := doc{"action_id": "office:desk"}
	status := doc{"action_id": "office:desk", "status": "verified"}
	receipt := doc{"goal_status": "complete", "modified": true, "mutation_started": true, "action_statuses": []any{status}}
	child := BatchJournal{Receipt: receipt}
	for _, actions := range []any{[]doc{action}, []any{action}} {
		if !officeCommitRecorded(child, doc{"actions": actions}) {
			t.Fatal("failed to match approved child", actions)
		}
	}
	for _, actions := range []any{nil, []doc{}, []any{nil}, []doc{action, action}, []any{action, action}, []any{doc{"action_id": "other"}}} {
		if officeCommitRecorded(child, doc{"actions": actions}) {
			t.Fatal("accepted invalid child scope", actions)
		}
	}
	plan := doc{"actions": []doc{action}}
	for key, value := range (doc{"modified": false, "mutation_started": false, "goal_status": "completed_with_residuals", "action_statuses": []any{status, status}}) {
		old := receipt[key]
		receipt[key] = value
		if officeCommitRecorded(child, plan) {
			t.Fatal("accepted receipt with invalid", key)
		}
		receipt[key] = old
	}
	status["status"] = "not_verified"
	if officeCommitRecorded(child, plan) {
		t.Fatal("accepted unverified predecessor")
	}
}
