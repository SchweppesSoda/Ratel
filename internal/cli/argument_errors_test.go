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
