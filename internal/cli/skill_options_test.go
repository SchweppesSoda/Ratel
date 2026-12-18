package cli

import (
	"slices"
	"strings"
	"testing"
)

func TestSkillOptionOrder(t *testing.T) {
	root, err := tree(routes)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args, program, format string
		targets               []string
	}{
		{"skills --format=json audit --format text --json --format=text", "ratel skills audit", "text", nil},
		{"skills --target doctor doctor --skill demo --json --format text", "ratel skills doctor", "text", []string{"doctor"}},
		{"skills --json clients verify --target codex --skill demo --format=text", "ratel skills clients verify", "text", []string{"codex"}},
		{"skills --format=json clients --format=text detect --json", "ratel skills clients detect", "json", nil},
	} {
		cmd, opts, err := parse(root, strings.Fields(tc.args))
		if err != nil || cmd.Program != tc.program || last(opts, "format") != tc.format || !slices.Equal(opts["target"], tc.targets) {
			t.Errorf("%s: got %s %v, %v", tc.args, cmd.Program, opts, err)
		}
	}
	for _, args := range []string{"skills --help doctor", "skills --unrecognized doctor", "skills --target doctor"} {
		argv := strings.Fields(args)
		if got := skillArguments(root, argv); !slices.Equal(got, argv) {
			t.Errorf("reordered %v to %v", argv, got)
		}
	}
}

func TestRetiredSkillWritesAreRejected(t *testing.T) {
	root, err := tree(routes)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range []string{"skills plan", "skills apply --yes", "skills audit --delete-skill demo", "skills doctor --skill demo --target codex --import-local", "skills clients detect --create-only", "skills clients verify --target codex --confirm-native-check --verified-version demo"} {
		if _, _, err := parse(root, strings.Fields(args)); err == nil {
			t.Errorf("unexpectedly accepted %s", args)
		}
	}
}
