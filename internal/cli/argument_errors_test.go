package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestArgumentErrorsBeforeDispatch(t *testing.T) {
	for _, args := range []string{
		"skills audit --format bad --format json",
		"skills audit --format json --format text --bad",
		"delete plan --orca-controller-only=one two --json",
		"delete plan --orca-controller-only one --json",
		"delete apply --plan-sha256 first --authorized-plan-sha256 second --json",
		"records --client native --client cindy --json",
		"operation status --operation-id first --operation-id second --json",
		"records --record-id -h --json",
		"describe --help=x --json",
	} {
		var out, diag bytes.Buffer
		code := Main(strings.Fields(args), strings.NewReader(""), &out, &diag)
		var body map[string]any
		if code != 2 || json.Unmarshal(out.Bytes(), &body) != nil ||
			body["schema_version"] != "ratel.error.v1" || body["status"] != "invalid_arguments" ||
			body["mutation_started"] != false || diag.Len() == 0 || body["message"] != strings.TrimSpace(diag.String()) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", args, code, out.String(), diag.String())
		}
	}
}

func TestExplicitOptionValues(t *testing.T) {
	root, err := tree(routes)
	if err != nil {
		t.Fatal(err)
	}
	_, options, err := parse(root, strings.Fields("delete plan --orca-controller-only one two --record-id=-h"))
	if err != nil || strings.Join(options["orca_controller_only"], " ") != "one two" || last(options, "record_id") != "-h" {
		t.Fatalf("unexpected parse: %v, %v", options, err)
	}
}

func TestRecordOptionsRejectConflictingScalarValues(t *testing.T) {
	root, err := tree(routes)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range []string{
		"delete apply --authorized-plan-sha256 first --plan-sha256=second",
		"delete apply --plan-sha256=first --authorized-plan-sha256 second",
		"delete plan --orca-controller-only one first --orca-controller-only one second",
		"delete plan --codex-home=first --codex-home second",
		"records --client native --client cindy",
		"operation status --operation-id first --operation-id second",
		"operation verify --operation-id fixture --plan first --plan second",
		"remote plan --local --client native --root first --root second",
		"agent apply --authorized-plan-sha256 first --authorized-plan-sha256 second",
	} {
		_, _, err := parse(root, strings.Fields(args))
		if err == nil || !strings.Contains(err.Error(), "conflicting values") || strings.Contains(err.Error(), "first") || strings.Contains(err.Error(), "second") {
			t.Errorf("conflicting selection was not safely rejected for %s: %v", args, err)
		}
	}
	_, o, err := parse(root, strings.Fields("delete apply --plan-sha256 same --authorized-plan-sha256=same --record-id first --record-id=second --engine codex --engine pi"))
	if err != nil || strings.Join(o["authorized_plan_sha256"], " ") != "same" || strings.Join(o["record_id"], " ") != "first second" || strings.Join(o["engine"], " ") != "codex pi" {
		t.Fatal("repeatable selection or identical approval changed", o, err)
	}
}
