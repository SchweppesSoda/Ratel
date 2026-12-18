package cli

import (
	"github.com/SchweppesSoda/Ratel/internal/agy"
	"github.com/SchweppesSoda/Ratel/internal/cindyrecords"
	"github.com/SchweppesSoda/Ratel/internal/frontrecords"
	"github.com/SchweppesSoda/Ratel/internal/native"
	"github.com/SchweppesSoda/Ratel/internal/orcarecords"
	"github.com/SchweppesSoda/Ratel/internal/records"
)

func jointOperation(words []string, o Options) (any, int, bool) {
	if r, rc, handled := cindyrecords.LocationOperation(words, o); handled {
		return r, rc, true
	}
	providers := map[string]native.JointProvider{
		"claude":      {Plan: records.ClaudeJointPlan, Validate: records.ClaudeJointValidate, Step: records.ClaudeJointStep, Hold: records.ClaudeJointHold},
		"pi":          {Plan: records.PiJointPlan, Validate: records.PiJointValidate, Step: records.PiJointStep, Hold: records.PiJointHold},
		"antigravity": {Plan: agy.AntigravityJointPlan, Validate: agy.AntigravityJointValidate, Step: agy.AntigravityJointStep, Hold: agy.AntigravityJointHold},
	}
	cindyPi := providers["pi"]
	cindyPi.Frontend = &native.JointAdapter{Plan: cindyrecords.PiJointPlan, FrontTx: cindyrecords.PiJointFront}
	cindyPi.Hold = records.PiJointHoldFrozen
	result, code, handled := native.JointOperation(words, o, map[string]native.JointAdapter{
		"native": {Plan: native.DesktopJointPlan, Front: native.DesktopJointFront},
		"cindy":  {Plan: cindyrecords.CindyJointPlan, FrontTx: cindyrecords.CindyJointFront, Providers: map[string]native.JointProvider{"antigravity": providers["antigravity"], "claude": providers["claude"], "pi": cindyPi}},
		"herdr":  {Plan: native.HerdrJointPlan, Front: native.HerdrJointFront, Providers: map[string]native.JointProvider{"claude": providers["claude"], "pi": providers["pi"]}},
		"orca":   {Plan: orcarecords.OrcaJointPlan, Front: orcarecords.OrcaJointFront, Providers: map[string]native.JointProvider{"claude": providers["claude"]}},
		"paseo":  {Plan: frontrecords.PaseoJointPlan, Front: frontrecords.PaseoJointFront, Providers: providers},
		"t3code": {Plan: frontrecords.T3JointPlan, Front: frontrecords.T3JointFront, Providers: providers},
	})
	if !handled && len(words) > 0 && words[0] == "delete" && len(o["claude_bin"])+len(o["pi_bin"]) != 0 {
		return map[string]any{"command": "delete", "goal_status": "blocked", "modified": false, "mutation_started": false,
			"error": "Explicit Claude and Pi binaries require a matching joint frontend plan."}, 3, true
	}
	return result, code, handled
}
