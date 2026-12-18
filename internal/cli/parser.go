// Package cli assembles the public argument and discovery trees from one catalog.
package cli

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

//go:embed catalog.json
var catalogBytes []byte

type Argument struct {
	Name       string   `json:"name"`
	Flags      []string `json:"flags"`
	Required   bool     `json:"required"`
	Nargs      any      `json:"nargs"`
	Repeatable bool     `json:"repeatable"`
	Help       *string  `json:"help"`
	Choices    []string `json:"choices,omitempty"`
	Metavar    any      `json:"metavar,omitempty"`
	Type       string   `json:"type,omitempty"`
}
type Group struct {
	Required  bool     `json:"required"`
	Arguments []string `json:"arguments"`
}
type Command struct {
	Program     string              `json:"program"`
	Description *string             `json:"description"`
	Arguments   []Argument          `json:"arguments"`
	Commands    map[string]*Command `json:"commands"`
	Exclusive   []Group             `json:"exclusive_groups"`
}
type catalog struct {
	Arguments []Argument
	Commands  map[string]struct {
		Description *string
		Arguments   []int
		Exclusive   []Group `json:"exclusive_groups"`
	}
}

// Only advertise leaves with a dispatcher in this build.
func tree(routes []string) (*Command, error) {
	var cat catalog
	if e := json.Unmarshal(catalogBytes, &cat); e != nil {
		return nil, e
	}
	node := func(key string) (*Command, error) {
		d, ok := cat.Commands[key]
		if !ok {
			return nil, fmt.Errorf("missing declaration for %s", key)
		}
		args := make([]Argument, 0, len(d.Arguments))
		for _, i := range d.Arguments {
			args = append(args, cat.Arguments[i])
		}
		return &Command{key, d.Description, args, map[string]*Command{}, d.Exclusive}, nil
	}
	root, e := node("ratel")
	if e != nil {
		return nil, e
	}
	for _, path := range routes {
		p := root
		for _, w := range strings.Fields(path) {
			child := p.Commands[w]
			if child == nil {
				child, e = node(p.Program + " " + w)
				if e != nil {
					return nil, e
				}
				p.Commands[w] = child
			}
			p = child
		}
	}
	return root, nil
}

type Options = map[string][]string

func last(o Options, k string) string {
	if a := o[k]; len(a) > 0 {
		return a[len(a)-1]
	}
	return ""
}
func validate(a Argument, v string) string {
	if len(a.Choices) > 0 && !slices.Contains(a.Choices, v) {
		return fmt.Sprintf("invalid choice: '%s' (choose from %s)", v, strings.Join(a.Choices, ", "))
	}
	switch a.Type {
	case "_root_path", "_absolute":
		if !filepath.IsAbs(v) {
			if a.Type == "_root_path" {
				return "Enter an absolute directory path"
			}
			return "Enter an absolute path"
		}
	case "_nonnegative_int", "int":
		i, e := strconv.Atoi(v)
		if e != nil || a.Type == "_nonnegative_int" && i < 0 {
			return "invalid integer value: " + v
		}
	case "_positive_float":
		f, e := strconv.ParseFloat(v, 64)
		if e != nil || math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 {
			return "expected a positive number"
		}
	case "_existing_codex_binary":
		st, e := os.Stat(v)
		if e != nil || !st.Mode().IsRegular() {
			return "Codex executable is unavailable"
		}
	}
	return ""
}

// Skills callers can put shared client options before a verb, including between
// "clients" and its action. Consume the value with its flag even when that
// value is itself a command name. Unknown options and help stay at their level.
func skillArguments(root *Command, argv []string) []string {
	n := root.Commands["skills"]
	if len(argv) < 3 || argv[0] != "skills" || n == nil || n.Commands["clients"] == nil || n.Commands["clients"].Commands["verify"] == nil {
		return argv
	}
	options := map[string]Argument{}
	for _, a := range n.Commands["clients"].Commands["verify"].Arguments {
		for _, flag := range a.Flags {
			options[flag] = a
		}
	}
	verbs := []string{"skills"}
	var prefix []string
	rest := argv[1:]
	for len(n.Commands) > 0 {
		for len(rest) > 0 && strings.HasPrefix(rest[0], "-") {
			flag, _, inline := strings.Cut(rest[0], "=")
			a, ok := options[flag]
			if !ok || a.Name == "help" {
				return argv
			}
			size := 1
			if !inline && a.Nargs != float64(0) {
				size++
			}
			if len(rest) <= size {
				return argv
			}
			prefix = append(prefix, rest[:size]...)
			rest = rest[size:]
		}
		if len(rest) == 0 || n.Commands[rest[0]] == nil {
			return argv
		}
		n = n.Commands[rest[0]]
		verbs = append(verbs, rest[0])
		rest = rest[1:]
	}
	return append(append(verbs, prefix...), rest...)
}

func parse(root *Command, argv []string) (*Command, Options, error) {
	argv = skillArguments(root, argv)
	n := root
	o := Options{}
	flags := map[string]Argument{}
	var positionals []Argument
	for len(argv) > 0 {
		if next := n.Commands[argv[0]]; next != nil {
			n = next
			argv = argv[1:]
		} else {
			break
		}
	}
	fail := func(s string) (*Command, Options, error) { return n, o, fmt.Errorf("%s: %s", n.Program, s) }
	for _, a := range n.Arguments {
		if len(a.Flags) == 0 {
			positionals = append(positionals, a)
		}
		for _, f := range a.Flags {
			flags[f] = a
		}
	}
	switch n.Program {
	case "ratel scan", "ratel records", "ratel delete", "ratel clean", "ratel purge", "ratel gui", "ratel agent doctor", "ratel agent plan":
		// The candidate accepts these selectors for explicit, isolated stores
		// while omitting them from public help/describe.
		for _, k := range []string{"appdata", "cindy_root", "cindy_db", "cindy_codex_home"} {
			f := "--" + strings.ReplaceAll(k, "_", "-")
			flags[f] = Argument{Name: k, Flags: []string{f}}
		}
	}
	// Repeated aliases must not silently replace a reviewed selector or
	// approval. Keep the command catalog authoritative for list options.
	verb, _, _ := strings.Cut(strings.TrimPrefix(n.Program, "ratel "), " ")
	recordCommand := slices.Contains([]string{"records", "delete", "operation", "remote", "agent", "clean", "purge"}, verb)
	end := false
	var unrecognized []string
	for len(argv) > 0 {
		token := argv[0]
		argv = argv[1:]
		if !end && token == "--" {
			end = true
			continue
		}
		flag, inline, hasInline := strings.Cut(token, "=")
		if !end && strings.HasPrefix(token, "-") {
			a, ok := flags[flag]
			if !ok {
				unrecognized = append(unrecognized, token)
				continue
			}
			if a.Name == "help" {
				if hasInline {
					return fail("argument -h/--help: ignored explicit argument '" + inline + "'")
				}
				o["help"] = []string{"true"}
				return n, o, nil
			}
			var vals []string
			if a.Nargs == float64(0) {
				if hasInline {
					return fail("argument " + flag + ": ignored explicit argument")
				}
				v := "true"
				if a.Name == "format" && flag == "--json" {
					v = "json"
				}
				vals = []string{v}
			} else {
				count := 1
				if a.Nargs == float64(2) {
					if hasInline {
						return fail("argument " + flag + ": expected 2 arguments")
					}
					count = 2
				}
				if hasInline {
					vals = append(vals, inline)
				}
				for len(vals) < count {
					if len(argv) == 0 || strings.HasPrefix(argv[0], "--") || argv[0] == "-h" {
						if count == 2 {
							return fail("argument " + flag + ": expected 2 arguments")
						}
						return fail("argument " + flag + ": expected one argument")
					}
					vals = append(vals, argv[0])
					argv = argv[1:]
				}
				for _, v := range vals {
					if reason := validate(a, v); reason != "" {
						return fail("argument " + flag + ": " + reason)
					}
				}
			}
			if !a.Repeatable {
				if prior := o[a.Name]; recordCommand && prior != nil && !slices.Equal(prior, vals) {
					return fail("argument " + flag + ": conflicting values for the same option")
				}
				o[a.Name] = vals
				continue
			}
			o[a.Name] = append(o[a.Name], vals...)
		} else {
			if len(positionals) == 0 {
				unrecognized = append(unrecognized, token)
				continue
			}
			a := positionals[0]
			positionals = positionals[1:]
			if s := validate(a, token); s != "" {
				return fail("argument " + a.Name + ": " + s)
			}
			o[a.Name] = []string{token}
		}
	}
	if len(n.Commands) > 0 && !slices.Contains(o["version"], "true") {
		return fail("a subcommand is required")
	}
	var missing []string
	for _, a := range n.Arguments {
		if a.Required && len(o[a.Name]) == 0 {
			flag := a.Name
			if len(a.Flags) > 0 {
				flag = a.Flags[0]
			}
			missing = append(missing, flag)
		}
	}
	if len(missing) > 0 {
		return fail("the following arguments are required: " + strings.Join(missing, ", "))
	}
	for _, g := range n.Exclusive {
		used := 0
		for _, name := range g.Arguments {
			if _, ok := o[name]; ok {
				used++
			}
		}
		if used > 1 || used == 0 && g.Required {
			return fail("select one of: --" + strings.ReplaceAll(strings.Join(g.Arguments, ", --"), "_", "-"))
		}
	}
	if len(unrecognized) > 0 {
		parent := "ratel"
		for _, group := range []string{"skills", "maintenance", "state"} {
			if strings.HasPrefix(n.Program, "ratel "+group+" ") {
				parent += " " + group
				break
			}
		}
		return n, o, fmt.Errorf("%s: unrecognized arguments: %s", parent, strings.Join(unrecognized, " "))
	}
	return n, o, nil
}
func help(w io.Writer, cmd *Command) {
	fmt.Fprintln(w, "Usage:", cmd.Program, "[options]")
	if cmd.Description != nil {
		fmt.Fprintln(w, *cmd.Description)
	}
	var keys []string
	for k := range cmd.Commands {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) > 0 {
		fmt.Fprintln(w, "\nCommands:", strings.Join(keys, ", "))
	}
	for _, a := range cmd.Arguments {
		flags := strings.Join(a.Flags, ", ")
		if flags == "" {
			flags = a.Name
		}
		h := ""
		if a.Help != nil {
			h = *a.Help
		}
		fmt.Fprintf(w, "  %-24s %s\n", flags, h)
	}
}
