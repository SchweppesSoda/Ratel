package gui

import (
	"bytes"
	"strings"
	"testing"
)

func TestApproveOnlyCurrentPreview(t *testing.T) {
	var calls []string
	run := func(words []string, o options) (any, int) {
		if len(o["platform"]) != 1 || o["platform"][0] != "native" || o["codex_home"][0] != "/explicit" {
			t.Fatal(o)
		}
		switch words[0] {
		case "records":
			calls = append(calls, "list")
			return document{"records": []document{{"thread_id": "chosen", "summary": document{"title": "示例"}}, {"thread_id": "keeper"}}}, 0
		case "delete":
			if len(o["thread_id"]) != 1 || o["thread_id"][0] != "chosen" {
				t.Fatal(o)
			}
			if len(o["yes"]) == 0 {
				calls = append(calls, "preview")
				return document{"confirmation_required": true, "plan_fingerprint": "frozen", "selected_actions": []document{{"thread_id": "chosen"}}}, 2
			}
			if o["clients_closed"][0] != "true" || o["plan_fingerprint"][0] != "frozen" {
				t.Fatal(o)
			}
			calls = append(calls, "apply")
			return document{"goal_status": "unknown", "modified": true}, 1
		}
		t.Fatal(words)
		return nil, 1
	}
	choice := "PREVIEW\t" + encoded("chosen")
	input := strings.Join([]string{"LIST", choice, "CANCEL", "APPLY\tCLIENTS_CLOSED", choice, "LIST", "APPLY\tCLIENTS_CLOSED", choice, "APPLY\tCLIENTS_CLOSED", "APPLY\tCLIENTS_CLOSED", "QUIT"}, "\n")
	var out bytes.Buffer
	if e := serve(strings.NewReader(input), &out, options{"codex_home": {"/explicit"}}, run); e != nil {
		t.Fatal(e)
	}
	if strings.Join(calls, ",") != "list,preview,preview,list,preview,apply" {
		t.Fatal(calls)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 10 || !strings.HasPrefix(lines[8], "ERROR\t") || !strings.HasPrefix(lines[9], "ERROR\t") {
		t.Fatal(lines)
	}
}
